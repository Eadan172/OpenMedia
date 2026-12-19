//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

// notifyFatal 在无控制台的窗口模式下弹出系统对话框，避免启动失败时毫无提示。
func notifyFatal(title, message string) {
	user32 := syscall.NewLazyDLL("user32.dll")
	messageBox := user32.NewProc("MessageBoxW")

	titlePtr, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	messagePtr, err := syscall.UTF16PtrFromString(message)
	if err != nil {
		return
	}
	// 0x00000010 = MB_ICONERROR
	messageBox.Call(0, uintptr(unsafe.Pointer(messagePtr)), uintptr(unsafe.Pointer(titlePtr)), 0x10)
}
