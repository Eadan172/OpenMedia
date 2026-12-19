//go:build windows

package proc

import (
	"os/exec"
	"syscall"
)

// hideWindow 设置 CREATE_NO_WINDOW，避免控制台子进程新建黑窗。
func hideWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
}
