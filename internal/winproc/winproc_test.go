package winproc

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

func TestHide(t *testing.T) {
	cmd := Hide(exec.Command("sc.exe", "query"))
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.HideWindow {
		t.Fatal("HideWindow не выставлен")
	}
	if cmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatal("CREATE_NO_WINDOW не выставлен")
	}
}
