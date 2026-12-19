// Package proc 统一创建外部工具子进程。
//
// yt-dlp 与 FFmpeg 都是控制台程序，而主程序以窗口模式运行（没有控制台），
// 直接创建子进程会让 Windows 为每个子进程弹出黑色控制台窗口。
// 这里统一加上隐藏窗口标记，避免启动自检、下载与合并时反复闪窗。
package proc

import (
	"context"
	"os/exec"
)

// Command 创建命令，并在 Windows 下要求不显示子进程窗口。
func Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	hideWindow(cmd)
	return cmd
}
