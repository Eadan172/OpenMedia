package main

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleImportList = "日语N1真题\n" +
	"2015.7\n" +
	"https://example.com/a?p=1\n" +
	"https://example.com/a?p=2\n" +
	"2015.12\n" +
	"https://example.com/b\n"

func TestImportDryRun(t *testing.T) {
	env := newTestEnv(t)
	env.request(t, http.MethodPost, "/api/attest", `{"acknowledged":true}`, true)

	body, _ := json.Marshal(map[string]any{
		"filename": "jlpt-n1.txt",
		"content":  sampleImportList,
		"dry_run":  true,
	})
	response, payload := env.request(t, http.MethodPost, "/api/import", string(body), true)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("预览应返回 200，实际 %d：%s", response.StatusCode, payload)
	}

	var parsed importResponse
	if err := json.Unmarshal(payload, &parsed); err != nil {
		t.Fatalf("响应不是合法 JSON：%v", err)
	}
	if parsed.TotalEntries != 3 || parsed.Folders != 2 {
		t.Fatalf("解析统计不正确：entries=%d folders=%d", parsed.TotalEntries, parsed.Folders)
	}
	if parsed.RootName != "jlpt-n1" || !strings.HasSuffix(parsed.RootPath, "jlpt-n1") {
		t.Fatalf("根目录命名不正确：name=%q path=%q", parsed.RootName, parsed.RootPath)
	}
	if len(parsed.Accepted) != 0 {
		t.Fatal("预览模式不应创建任务")
	}
	if len(parsed.Preview) != 3 {
		t.Fatalf("预览应返回 3 条，实际 %d", len(parsed.Preview))
	}
}

func TestImportSubmitsTasksWithFolder(t *testing.T) {
	env := newTestEnv(t)
	env.request(t, http.MethodPost, "/api/attest", `{"acknowledged":true}`, true)

	body, _ := json.Marshal(map[string]any{
		"filename":  "jlpt-n1.txt",
		"content":   sampleImportList,
		"quality":   "720",
		"subtitles": false,
	})
	response, payload := env.request(t, http.MethodPost, "/api/import", string(body), true)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("导入应返回 200，实际 %d：%s", response.StatusCode, payload)
	}

	var parsed importResponse
	if err := json.Unmarshal(payload, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Accepted) != 3 {
		t.Fatalf("应提交 3 条任务，实际 %d", len(parsed.Accepted))
	}

	tasks, err := env.app.store.List(context.Background(), "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 3 {
		t.Fatalf("数据库应有 3 条记录，实际 %d", len(tasks))
	}

	folders := make(map[string]bool)
	for _, task := range tasks {
		if task.OutputRoot == "" || task.RelDir == "" {
			t.Fatalf("任务缺少归档目录信息：%+v", task)
		}
		if strings.Contains(task.RelDir, "..") {
			t.Fatalf("归档目录不应包含上级跳转：%q", task.RelDir)
		}
		folders[task.RelDir] = true
	}
	if !folders["jlpt-n1\\日语N1真题\\2015.7"] && !folders["jlpt-n1/日语N1真题/2015.7"] {
		t.Fatalf("归档目录不符合层级规则：%v", folders)
	}
}

func TestImportRequiresAttestation(t *testing.T) {
	env := newTestEnv(t)
	body, _ := json.Marshal(map[string]any{
		"filename": "x.txt",
		"content":  sampleImportList,
		"dry_run":  true,
	})
	response, _ := env.request(t, http.MethodPost, "/api/import", string(body), true)
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("未确认授权声明应返回 403，实际 %d", response.StatusCode)
	}
}

func TestImportRejectsInvalidURLAndContinues(t *testing.T) {
	env := newTestEnv(t)
	env.request(t, http.MethodPost, "/api/attest", `{"acknowledged":true}`, true)

	content := "标题\nftp://invalid.example/a\nhttps://example.com/ok\n"
	body, _ := json.Marshal(map[string]any{
		"filename": "mixed.txt",
		"content":  content,
	})
	response, payload := env.request(t, http.MethodPost, "/api/import", string(body), true)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("部分失败不应中断导入，实际 %d：%s", response.StatusCode, payload)
	}

	var parsed importResponse
	if err := json.Unmarshal(payload, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Accepted) != 1 {
		t.Fatalf("有效链接应被提交，实际 %d", len(parsed.Accepted))
	}
	if len(parsed.Rejected) != 1 {
		t.Fatalf("无效链接应被拒绝，实际 %d", len(parsed.Rejected))
	}
}

func TestImportAcceptsLargePastedContent(t *testing.T) {
	env := newTestEnv(t)
	env.request(t, http.MethodPost, "/api/attest", `{"acknowledged":true}`, true)

	var builder strings.Builder
	builder.WriteString("日语N1真题\n")
	builder.WriteString("https://example.com/a\n")
	// 注释行只增加体积，不产生额外条目。
	for i := 0; i < 4000; i++ {
		builder.WriteString("# " + strings.Repeat("注", 120) + "\n")
	}

	body, _ := json.Marshal(map[string]any{
		"filename": "big.txt",
		"content":  builder.String(),
		"dry_run":  true,
	})
	if len(body) <= 1<<20 {
		t.Fatalf("测试数据应超过 1 MiB，实际 %d", len(body))
	}

	response, payload := env.request(t, http.MethodPost, "/api/import", string(body), true)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("大于 1 MiB 的粘贴内容应可解析，实际 %d：%s", response.StatusCode, payload)
	}
}

func TestImportRenamesRootWhenFileConflicts(t *testing.T) {
	env := newTestEnv(t)
	env.request(t, http.MethodPost, "/api/attest", `{"acknowledged":true}`, true)

	// 导入根目录下已存在同名文件时，不能再用这个名字建目录。
	root := env.app.importRootDir()
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "jlpt-n1"), []byte("占位"), 0o644); err != nil {
		t.Fatal(err)
	}

	body, _ := json.Marshal(map[string]any{
		"filename": "jlpt-n1.txt",
		"content":  sampleImportList,
	})
	response, payload := env.request(t, http.MethodPost, "/api/import", string(body), true)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("同名文件不应导致导入失败，实际 %d：%s", response.StatusCode, payload)
	}

	var parsed importResponse
	if err := json.Unmarshal(payload, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.RootName != "jlpt-n1-2" {
		t.Fatalf("应与同名文件区分开，实际根目录名：%q", parsed.RootName)
	}
	if info, err := os.Stat(filepath.Join(root, parsed.RootName)); err != nil || !info.IsDir() {
		t.Fatalf("导入目录未创建：%v", err)
	}
}

func TestImportMultipartUpload(t *testing.T) {
	env := newTestEnv(t)
	env.request(t, http.MethodPost, "/api/attest", `{"acknowledged":true}`, true)

	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	part, err := writer.CreateFormFile("file", "jlpt-n1.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte(sampleImportList)); err != nil {
		t.Fatal(err)
	}
	if err := writer.WriteField("dry_run", "1"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	request, err := http.NewRequest(http.MethodPost, env.server.URL+"/api/import", &buffer)
	if err != nil {
		t.Fatal(err)
	}
	request.Host = "127.0.0.1:8765"
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("X-OpenMedia-Token", env.token)

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("文件上传应返回 200，实际 %d", response.StatusCode)
	}

	var parsed importResponse
	if err := json.NewDecoder(response.Body).Decode(&parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.TotalEntries != 3 || parsed.RootName != "jlpt-n1" {
		t.Fatalf("上传解析结果不正确：%+v", parsed)
	}
}
