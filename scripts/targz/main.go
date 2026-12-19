// Command targz 把目录打包为 tar.gz。
//
// 用于在 Windows 上生成 macOS / Linux 发布包：tar 头由标准库写入，
// 可显式设置文件权限位，保证解压后二进制仍是可执行的 0755。
package main

import (
	"archive/tar"
	"compress/gzip"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

func main() {
	source := flag.String("src", "", "要打包的目录")
	target := flag.String("dst", "", "输出的 tar.gz 路径")
	execSuffixes := flag.String("exec", "", "需要 0755 权限的路径后缀，逗号分隔")
	prefix := flag.String("prefix", "", "归档内的顶层目录名，默认取源目录名")
	flag.Parse()

	if *source == "" || *target == "" {
		fmt.Fprintln(os.Stderr, "用法：targz -src <目录> -dst <文件.tar.gz> [-exec 后缀1,后缀2] [-prefix 名称]")
		os.Exit(2)
	}
	if err := archive(*source, *target, *execSuffixes, *prefix); err != nil {
		fmt.Fprintln(os.Stderr, "打包失败：", err)
		os.Exit(1)
	}
}

func archive(source, target, execSuffixes, prefix string) error {
	suffixes := []string{}
	for _, item := range strings.Split(execSuffixes, ",") {
		if item = strings.TrimSpace(item); item != "" {
			suffixes = append(suffixes, filepath.ToSlash(item))
		}
	}

	root, err := filepath.Abs(source)
	if err != nil {
		return err
	}
	if prefix == "" {
		prefix = filepath.Base(root)
	}

	file, err := os.Create(target)
	if err != nil {
		return err
	}
	defer file.Close()

	gzipWriter := gzip.NewWriter(file)
	defer gzipWriter.Close()

	writer := tar.NewWriter(gzipWriter)
	defer writer.Close()

	var entries []string
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		entries = append(entries, path)
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(entries)

	for _, item := range entries {
		if item == root {
			continue
		}
		info, err := os.Stat(item)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, item)
		if err != nil {
			return err
		}
		name := path.Join(prefix, filepath.ToSlash(relative))

		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		header.Name = name
		if info.IsDir() {
			header.Name += "/"
			header.Mode = 0o755
		} else if needsExecutable(name, suffixes) {
			header.Mode = 0o755
		} else {
			header.Mode = 0o644
		}
		header.Uid = 0
		header.Gid = 0
		header.Uname = "root"
		header.Gname = "wheel"
		if err := writer.WriteHeader(header); err != nil {
			return err
		}
		if info.IsDir() {
			continue
		}
		opened, err := os.Open(item)
		if err != nil {
			return err
		}
		if _, err := io.Copy(writer, opened); err != nil {
			opened.Close()
			return err
		}
		opened.Close()
	}
	return nil
}

func needsExecutable(name string, suffixes []string) bool {
	for _, suffix := range suffixes {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}
