package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/openmedia/openmedia/internal/diagnostics"
	"github.com/openmedia/openmedia/internal/downloader"
	"github.com/openmedia/openmedia/internal/history"
	"github.com/openmedia/openmedia/internal/queue"
	"github.com/openmedia/openmedia/internal/rights"
)

// version 为产品版本号，随发布更新。
const version = "1.3.0"

// boundaryNotice 会在启动日志、界面与文档中重复出现，避免用户误解平台覆盖范围。
const boundaryNotice = "平台覆盖列表不代表所有链接都能 100% 下载成功；登录要求、地区限制、视频权限与平台接口变更都会影响实际可用性。"

func main() {
	addr := flag.String("addr", "127.0.0.1:8765", "本地监听地址，只允许回环地址")
	dataDir := flag.String("data", defaultDataDir(), "数据目录（SQLite、设置与日志）")
	outputDir := flag.String("output", "", "下载输出目录；为空时使用设置中的值")
	importRoot := flag.String("import-root", "", "批量导入工作根目录；默认与 MVP 文件夹同级")
	ytdlpPath := flag.String("ytdlp", "", "yt-dlp 可执行文件路径，默认从 PATH 查找")
	ffmpegPath := flag.String("ffmpeg", "", "FFmpeg 可执行文件路径，默认从 PATH 查找")
	webDir := flag.String("web", "web", "本地界面静态文件目录")
	// 不带任何参数启动（例如双击图标）按应用模式运行：自动打开浏览器并复用已运行实例。
	openUI := flag.Bool("open", len(os.Args) == 1, "启动后自动打开默认浏览器")
	flag.Parse()

	log.SetFlags(log.LstdFlags)

	if !rights.IsLoopbackAddr(*addr) {
		fatal("拒绝启动：监听地址 %q 不是回环地址。OpenMedia 只允许绑定 127.0.0.1、::1 或 localhost。", *addr)
	}

	if *openUI && instanceRunning(*addr) {
		log.Printf("检测到已运行的实例，直接打开界面：http://%s/", *addr)
		openLocalUI(*addr)
		return
	}

	if err := os.MkdirAll(*dataDir, 0o755); err != nil {
		fatal("无法创建数据目录：%v", err)
	}

	// 日志同时输出到控制台与数据目录下的滚动日志文件，便于事后排查。
	logPath := filepath.Join(*dataDir, "logs", "openmedia.log")
	if logWriter, err := diagnostics.NewRotatingWriter(logPath, 5<<20); err != nil {
		log.Printf("警告：无法写入日志文件（%v），仅输出到控制台", err)
	} else {
		defer logWriter.Close()
		// 窗口模式（-H windowsgui）没有控制台，stderr 写入会失败；
		// 用容错写入器包一层，避免 MultiWriter 因 stderr 出错而中断日志文件写入。
		log.SetOutput(io.MultiWriter(logWriter, softWriter{os.Stderr}))
	}

	log.Printf("OpenMedia %s 启动中", version)
	log.Printf("边界提示：%s", boundaryNotice)
	log.Printf("日志文件：%s", logPath)

	store, err := history.Open(filepath.Join(*dataDir, "downloads.db"))
	if err != nil {
		fatal("初始化历史数据库失败：%v", err)
	}
	defer store.Close()

	startupCtx := context.Background()
	if interrupted, err := store.MarkInterrupted(startupCtx); err != nil {
		log.Printf("警告：%v", err)
	} else if interrupted > 0 {
		log.Printf("已将 %d 个上次异常中断的任务标记为 interrupted，可在任务中心继续下载", interrupted)
	}

	settingsStore, err := loadSettings(filepath.Join(*dataDir, "settings.json"))
	if err != nil {
		fatal("读取设置失败：%v", err)
	}
	// 便携包通过 -output 把下载目录固定在包内，且不写回设置文件，
	// 避免用户移动解压目录后留下失效的绝对路径。
	settingsStore.OverrideOutputDir(*outputDir)
	settingsStore.OverrideImportRoot(*importRoot)
	settings := settingsStore.Snapshot()

	// 命令行参数优先于设置文件；都为空时优先使用随包的 runtime/ 隔离环境。
	effectiveYtDlp := firstNonEmpty(*ytdlpPath, settings.YtDlpPath, bundledTool("yt-dlp"))
	effectiveFFmpeg := firstNonEmpty(*ffmpegPath, settings.FFmpegPath, bundledTool("ffmpeg"))
	effectiveOutput := settings.OutputDir

	runner := downloader.New(downloader.Options{
		YtDlpPath:              effectiveYtDlp,
		FFmpegPath:             effectiveFFmpeg,
		OutputDir:              effectiveOutput,
		FilenameTemplate:       settings.FilenameTemplate,
		SubtitleLangs:          settings.SubtitleLanguages,
		Attestation:            settings.Attestation,
		CompatibilityTranscode: settings.CompatibilityTranscode,
		CookiesFile:            settings.CookiesFile,
		CookiesBrowser:         settings.CookiesBrowser,
	})

	checkCtx, cancelCheck := context.WithTimeout(startupCtx, 10*time.Second)
	report := diagnostics.Check(checkCtx, effectiveYtDlp, effectiveFFmpeg)
	cancelCheck()
	log.Printf("依赖自检：%s", report.Summary())
	for _, tool := range report.Tools {
		if tool.Available {
			log.Printf("  - %s: %s（%s）", tool.Name, tool.Version, tool.Path)
		} else {
			log.Printf("  - %s: %s", tool.Name, diagnostics.DescribeMissing(tool))
		}
	}
	for _, tool := range report.Tools {
		if tool.Name == "yt-dlp" && tool.Available {
			runner.Update(downloader.Options{
				ToolVersion:            tool.Version,
				CompatibilityTranscode: settings.CompatibilityTranscode,
				CookiesFile:            settings.CookiesFile,
				CookiesBrowser:         settings.CookiesBrowser,
			})
		}
	}

	manager := queue.NewManager(store, runner, runner, settings.MaxConcurrency)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	manager.Start(ctx)

	// 相对路径的界面目录按可执行文件位置解析，保证从 macOS .app 或应用菜单启动时也能找到 web/。
	resolvedWebDir := *webDir
	if !filepath.IsAbs(resolvedWebDir) {
		if executable, err := os.Executable(); err == nil {
			candidate := filepath.Join(filepath.Dir(executable), resolvedWebDir)
			if info, err := os.Stat(filepath.Join(candidate, "index.html")); err == nil && !info.IsDir() {
				resolvedWebDir = candidate
			}
		}
	}

	guard := rights.NewGuard(*addr)
	application := &app{
		version:           version,
		runner:            runner,
		manager:           manager,
		store:             store,
		settings:          settingsStore,
		guard:             guard,
		webDir:            resolvedWebDir,
		dataDir:           *dataDir,
		logPath:           logPath,
		importRootDefault: defaultImportRoot(),
		startedAt:         time.Now(),
		shutdown:          stop,
	}

	server := &http.Server{
		Addr:              *addr,
		Handler:           guard.Require(application.routes()),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("本地界面：http://%s/（仅本机可访问）", *addr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("HTTP 服务异常退出：%v", err)
			stop()
		}
	}()

	if *openUI {
		go func() {
			time.Sleep(700 * time.Millisecond)
			openLocalUI(*addr)
		}()
	}

	<-ctx.Done()
	log.Println("正在关闭：停止接收新任务…")

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelShutdown()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("关闭 HTTP 服务时出错：%v", err)
	}
	manager.Close()
	log.Println("已退出。进行中的任务已记录为 interrupted，下次启动可继续。")
}

// softWriter 忽略底层写入错误，用于可能失效的 stderr。
type softWriter struct{ w io.Writer }

func (s softWriter) Write(p []byte) (int, error) {
	_, _ = s.w.Write(p)
	return len(p), nil
}

// fatal 记录致命错误并退出；窗口模式下额外弹窗，避免无控制台时静默失败。
func fatal(format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	log.Print(message)
	notifyFatal("OpenMedia 启动失败", message)
	os.Exit(1)
}

// instanceRunning 判断本地端口是否已被占用，用于复用已启动的实例。
func instanceRunning(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, 800*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// openLocalUI 用系统默认浏览器打开本地界面。
func openLocalUI(addr string) {
	target := "http://" + addr + "/"
	var err error
	switch runtime.GOOS {
	case "windows":
		err = exec.Command("rundll32", "url.dll,FileProtocolHandler", target).Start()
	case "darwin":
		err = exec.Command("open", target).Start()
	default:
		err = exec.Command("xdg-open", target).Start()
	}
	if err != nil {
		log.Printf("无法自动打开浏览器：%v，请手动访问 %s", err, target)
	}
}

func defaultDataDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "data"
	}
	return filepath.Join(dir, "OpenMedia")
}

// bundledTool 在程序附近的 runtime/ 目录中查找随包外部工具。
// 依次尝试 exe 同级、上一级、上两级与当前工作目录，这样 dist\openmedia.exe
// 也能命中项目根目录下的 runtime\，避免只在 PATH 中找不到工具。
// 全部落空时返回空字符串，由调用方回退到 PATH 查找。
func bundledTool(name string) string {
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	fileName := name + suffix

	var dirs []string
	if executable, err := os.Executable(); err == nil {
		dir := filepath.Dir(executable)
		for i := 0; i < 3; i++ {
			dirs = append(dirs, dir)
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, wd)
	}

	for _, dir := range dirs {
		candidate := filepath.Join(dir, "runtime", fileName)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

// defaultImportRoot 返回批量导入的默认工作根目录：与 MVP 文件夹同级。
// 开发构建位于 dist 子目录时，先回退到项目根，再取其父目录。
func defaultImportRoot() string {
	exe, exeErr := os.Executable()
	if exeErr == nil {
		dir := filepath.Dir(exe)
		if strings.EqualFold(filepath.Base(dir), "dist") {
			dir = filepath.Dir(dir)
		}
		if isProjectRoot(dir) {
			return filepath.Dir(dir)
		}
	}
	if wd, err := os.Getwd(); err == nil && isProjectRoot(wd) {
		return filepath.Dir(wd)
	}
	if exeErr != nil {
		return "."
	}
	return filepath.Dir(filepath.Dir(exe))
}

func isProjectRoot(dir string) bool {
	for _, marker := range []string{"go.mod", "start.cmd"} {
		if info, err := os.Stat(filepath.Join(dir, marker)); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// 编译期断言：确保执行器实现调度器所需的接口。
var (
	_ queue.Inspector = (*downloader.Runner)(nil)
	_ queue.Executor  = (*downloader.Runner)(nil)
	_ queue.Store     = (*history.Store)(nil)
)
