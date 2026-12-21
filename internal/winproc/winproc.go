// Package winproc настраивает запуск вспомогательных консольных процессов.
package winproc

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// Hide подавляет создание отдельного консольного окна для дочернего процесса.
// GUI-приложение собрано с -H=windowsgui и не имеет консоли, поэтому каждый
// запуск sc.exe/tasklist.exe/ping.exe без этого флага открывал бы новое окно.
func Hide(cmd *exec.Cmd) *exec.Cmd {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
	return cmd
}
