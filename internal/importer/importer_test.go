package importer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseHierarchyAndCleaning(t *testing.T) {
	input := "\ufeff# 这是标注行，应跳过\n" +
		"周业繁（2015-2025）单词+语法\n" +
		"\n" +
		"　2015.7　\n" +
		"https://example.com/a?p=1\n" +
		"https://example.com/a?p=2\n" +
		"\n" +
		"* 另一条标注\n" +
		"2015.12\n" +
		"https://example.com/b\n"

	result, err := Parse(strings.NewReader(input), "jlpt-n1.txt")
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if result.RootName != "jlpt-n1" {
		t.Fatalf("根目录名应去掉清单扩展名，实际：%q", result.RootName)
	}
	if len(result.Entries) != 3 {
		t.Fatalf("应解析出 3 条链接，实际：%d", len(result.Entries))
	}
	if result.SkippedLines != 2 {
		t.Fatalf("应跳过 2 行标注，实际：%d", result.SkippedLines)
	}
	if result.FolderCount() != 2 {
		t.Fatalf("应有 2 个末级目录，实际：%d", result.FolderCount())
	}

	first := result.Entries[0]
	want := []string{"周业繁（2015-2025）单词+语法", "2015.7"}
	if strings.Join(first.Folders, "|") != strings.Join(want, "|") {
		t.Fatalf("目录层级不正确：%v", first.Folders)
	}
	if first.Line != 5 {
		t.Fatalf("行号应记录链接所在行，实际：%d", first.Line)
	}
	if result.Entries[2].Folders[1] != "2015.12" {
		t.Fatalf("第二个日期目录不正确：%v", result.Entries[2].Folders)
	}
}

func TestParseMultiLevelAndInlineHeading(t *testing.T) {
	input := "一级标题\n" +
		"语法\n" +
		"2016.7 https://example.com/c\n" +
		"https://example.com/d\n"

	result, err := Parse(strings.NewReader(input), "notes")
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if len(result.Entries) != 2 {
		t.Fatalf("应解析出 2 条链接，实际：%d", len(result.Entries))
	}
	want := []string{"一级标题", "语法", "2016.7"}
	if strings.Join(result.Entries[0].Folders, "|") != strings.Join(want, "|") {
		t.Fatalf("多级层级不正确：%v", result.Entries[0].Folders)
	}
	// 同一行内的第二段链接没有行内标题，沿用上一级。
	if strings.Join(result.Entries[1].Folders, "|") != strings.Join(want, "|") {
		t.Fatalf("同一行多个链接应共享层级：%v", result.Entries[1].Folders)
	}
}

func TestParseSeparatedCollections(t *testing.T) {
	input := "合集A\n" +
		"2015.7\n" +
		"https://example.com/a1\n" +
		"https://example.com/a2\n" +
		"++++++++++++++++++\n" +
		"合集B\n" +
		"https://example.com/b1\n" +
		"++++++++++++++++++\n" +
		"合集C\n" +
		"Unit1\n" +
		"https://example.com/c1\n" +
		"Unit2\n" +
		"https://example.com/c2\n"

	result, err := Parse(strings.NewReader(input), "jlpt-n1.txt")
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if len(result.Entries) != 5 {
		t.Fatalf("应解析出 5 条链接，实际：%d", len(result.Entries))
	}

	want := []string{
		"合集A|2015.7",
		"合集A|2015.7",
		"合集B",
		"合集C|Unit1",
		"合集C|Unit2",
	}
	for i, entry := range result.Entries {
		if got := strings.Join(entry.Folders, "|"); got != want[i] {
			t.Fatalf("第 %d 条层级不正确：%q，期望 %q", i, got, want[i])
		}
	}
	// 分隔符不应被当成标题占用目录，合集之间互不嵌套。
	if result.FolderCount() != 4 {
		t.Fatalf("应有 4 个目录，实际：%d", result.FolderCount())
	}
}

func TestParseSkipsInvalidLines(t *testing.T) {
	input := "只有标题\n没有链接\n"
	if _, err := Parse(strings.NewReader(input), "x.txt"); err == nil {
		t.Fatal("没有链接时应返回错误")
	}

	input = "标题\n---\nhttps://example.com/x\n"
	result, err := Parse(strings.NewReader(input), "x.txt")
	if err != nil {
		t.Fatalf("分隔线不应影响解析：%v", err)
	}
	if len(result.Entries) != 1 || len(result.Entries[0].Folders) != 1 {
		t.Fatalf("分隔线应被跳过：%+v", result.Entries)
	}
}

func TestEntriesNotMutatedByLaterHeadings(t *testing.T) {
	input := "一级\nA\nhttps://example.com/1\nB\nhttps://example.com/2\n"
	result, err := Parse(strings.NewReader(input), "x.txt")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Entries) != 2 {
		t.Fatalf("应有 2 条记录，实际 %d", len(result.Entries))
	}
	if strings.Join(result.Entries[0].Folders, "|") != "一级|A" {
		t.Fatalf("后续标题不应修改已生成的条目：%v", result.Entries[0].Folders)
	}
	if strings.Join(result.Entries[1].Folders, "|") != "一级|B" {
		t.Fatalf("第二个条目层级错误：%v", result.Entries[1].Folders)
	}
}

func TestRootNameSanitization(t *testing.T) {
	cases := map[string]string{
		"jlpt-n1.txt":        "jlpt-n1",
		"./tmp/jlpt-n1.txt":  "jlpt-n1",
		"a:b?.txt":           "a_b_",
		"":                   "",
		"..":                 "",
		"CON":                "CON_",
		"LIST.CSV":           "LIST",
		"周业繁（2015-2025）.txt": "周业繁（2015-2025）",
		"计划 2015.7":          "计划 2015.7",
	}
	for input, want := range cases {
		if got := RootName(input); got != want {
			t.Fatalf("RootName(%q) = %q，期望 %q", input, got, want)
		}
	}
}

func TestFindExistingByMediaID(t *testing.T) {
	dir := t.TempDir()
	mediaID := "BV1WREH6DEHR_p56"

	if _, found := FindExistingByMediaID(dir, mediaID); found {
		t.Fatal("空目录不应判定为已存在")
	}

	// 只有临时文件与封面时不应判定为已完成。
	for _, name := range []string{
		"视频 [" + mediaID + "].mp4.part",
		"视频 [" + mediaID + "].cover.jpg",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, found := FindExistingByMediaID(dir, mediaID); found {
		t.Fatal("临时文件与封面不应视为已完成下载")
	}

	finalPath := filepath.Join(dir, "视频 ["+mediaID+"].mp4")
	if err := os.WriteFile(finalPath, []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	foundPath, found := FindExistingByMediaID(dir, mediaID)
	if !found || foundPath != finalPath {
		t.Fatalf("应命中已完成文件，实际：%q found=%v", foundPath, found)
	}
}

func TestParseLargeInput(t *testing.T) {
	var builder strings.Builder
	builder.WriteString("大清单\n")
	const sections = 5000
	for i := 0; i < sections; i++ {
		builder.WriteString(fmt.Sprintf("2025.%d\n", i%12+1))
		builder.WriteString(fmt.Sprintf("https://example.com/v/%d\n", i))
	}

	result, err := Parse(strings.NewReader(builder.String()), "large.txt")
	if err != nil {
		t.Fatalf("大文件解析失败：%v", err)
	}
	if len(result.Entries) != sections {
		t.Fatalf("应解析 %d 条，实际 %d", sections, len(result.Entries))
	}
	if result.TotalLines != sections*2+1 {
		t.Fatalf("行数统计不正确：%d", result.TotalLines)
	}
}
