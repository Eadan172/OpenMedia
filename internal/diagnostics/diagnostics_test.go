package diagnostics

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		output   string
		expected Category
	}{
		{"ERROR: Sign in to confirm your age", CategoryLoginRequired},
		{"ERROR: Could not copy Chrome cookie database", CategoryCookieRequired},
		{"ERROR: [Douyin] 12345: Fresh cookies (not necessarily logged in) are needed", CategoryCookieRequired},
		{"ERROR: Video unavailable", CategoryPrivate},
		{"ERROR: This video is not available in your country", CategoryGeoBlocked},
		{"ERROR: Requested format is not available", CategoryFormatUnavailable},
		{"OSError: [Errno 28] No space left on device", CategoryDiskFull},
		{"ERROR: Unable to extract data", CategoryExtractorOutdated},
		{"socket.timeout: The read operation timed out", CategoryNetwork},
		{"something completely unexpected", CategoryUnknown},
	}

	for _, testCase := range cases {
		problem := Classify(testCase.output)
		if problem.Category != testCase.expected {
			t.Fatalf("Classify(%q) = %s，期望 %s", testCase.output, problem.Category, testCase.expected)
		}
		if problem.Message == "" || problem.Action == "" {
			t.Fatalf("分类结果必须包含提示与建议：%+v", problem)
		}
	}
}

func TestClassifyErr(t *testing.T) {
	if ClassifyErr(nil) != nil {
		t.Fatal("nil 错误应返回 nil")
	}
	original := &Problem{Category: CategoryDiskFull, Message: "空间不足", Action: "清理磁盘"}
	if got := ClassifyErr(original); got != original {
		t.Fatal("已有 Problem 应原样返回")
	}
	if got := ClassifyErr(errors.New("connection reset")); got.Category != CategoryNetwork {
		t.Fatalf("普通错误应被归类，实际：%s", got.Category)
	}
}

func TestReadTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	if err := os.WriteFile(path, []byte("line1\nline2\nline3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, err := ReadTail(path, 2)
	if err != nil {
		t.Fatalf("读取失败：%v", err)
	}
	if len(lines) != 2 || lines[0] != "line2" || lines[1] != "line3" {
		t.Fatalf("尾部读取不正确：%v", lines)
	}

	missing, err := ReadTail(filepath.Join(t.TempDir(), "none.log"), 5)
	if err != nil || len(missing) != 0 {
		t.Fatalf("文件不存在时应返回空列表：%v %v", missing, err)
	}
}

func TestRotatingWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rotate.log")
	writer, err := NewRotatingWriter(path, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()

	if _, err := writer.Write([]byte(strings.Repeat("a", 40) + "\n")); err != nil {
		t.Fatal(err)
	}
	// 第二次写入会超过上限，触发轮转。
	if _, err := writer.Write([]byte(strings.Repeat("b", 40) + "\n")); err != nil {
		t.Fatal(err)
	}

	current, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(current), "bbbb") {
		t.Fatalf("轮转后当前文件应包含新内容：%q", string(current))
	}
	backup, err := os.ReadFile(path + ".1")
	if err != nil {
		t.Fatalf("应生成备份文件：%v", err)
	}
	if !strings.Contains(string(backup), "aaaa") {
		t.Fatalf("备份文件应包含旧内容：%q", string(backup))
	}
}
