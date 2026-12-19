//go:build !windows

package main

// notifyFatal 在非 Windows 平台只依赖日志输出。
func notifyFatal(title, message string) {}
