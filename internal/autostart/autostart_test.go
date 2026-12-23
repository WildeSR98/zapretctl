package autostart

import (
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// TestSet читает и пишет временный раздел под HKCU и удаляет его целиком.
func TestSet(t *testing.T) {
	parent := `Software\zapretctl-test-` + strings.ReplaceAll(t.Name(), "/", "-")
	oldKey := Key
	Key = parent + `\Run`
	t.Cleanup(func() {
		registry.DeleteKey(registry.CURRENT_USER, Key)
		if err := registry.DeleteKey(registry.CURRENT_USER, parent); err != nil {
			t.Errorf("временный раздел %s не удалён: %v", parent, err)
		}
		Key = oldKey
	})

	if on, err := Enabled(); err != nil || on {
		t.Fatalf("до записи: включено=%v, ошибка=%v", on, err)
	}
	if err := Set(false, ""); err != nil {
		t.Fatalf("выключение без записи: %v", err)
	}

	const cmd = `"C:\ProgramData\zapretctl\zapretctl-gui.exe" --root "C:\ProgramData\zapretctl\zapret"`
	if err := Set(true, cmd); err != nil {
		t.Fatalf("включение: %v", err)
	}
	if on, err := Enabled(); err != nil || !on {
		t.Fatalf("после включения: включено=%v, ошибка=%v", on, err)
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, Key, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := key.GetStringValue(Value)
	key.Close()
	if err != nil || got != cmd {
		t.Errorf("в реестре %q (%v), ожидалось %q", got, err, cmd)
	}

	if err := Set(false, ""); err != nil {
		t.Fatalf("выключение: %v", err)
	}
	if on, err := Enabled(); err != nil || on {
		t.Errorf("после выключения: включено=%v, ошибка=%v", on, err)
	}
}

func TestCommand(t *testing.T) {
	// Кавычки ставятся только там, где без них нельзя: как у cmd.exe.
	for exe, want := range map[string]string{
		`C:\zapretctl-gui.exe`:                  `C:\zapretctl-gui.exe --root C:\ProgramData\zapretctl\zapret`,
		`C:\Program Files\zapretctl\zapret.exe`: `"C:\Program Files\zapretctl\zapret.exe" --root C:\ProgramData\zapretctl\zapret gui`,
		`C:\my dist\`:                           `"C:\my dist\\" --root C:\ProgramData\zapretctl\zapret`,
	} {
		args := []string{"--root", `C:\ProgramData\zapretctl\zapret`}
		if strings.HasSuffix(exe, `\zapret.exe`) {
			args = append(args, "gui")
		}
		if got := Command(exe, args...); got != want {
			t.Errorf("Command(%s) = %q, ожидалось %q", exe, got, want)
		}
	}
}
