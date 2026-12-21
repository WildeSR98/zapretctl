package winws

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestVTFilter подаёт поток псевдоконсоли по одному байту: управляющие
// последовательности при этом разрезаны между чтениями.
func TestVTFilter(t *testing.T) {
	in := "\x1b[?9001h\x1b[2J\x1b[Hgoogle version v1.0.7\r\n" +
		"Loading hostlist \"C:\\l.txt\"\x1b]0;zapret\x07\r\nwith\ttab\rprogress 100%\r\n" +
		"done\x1b[1;31m!\x1b[0m\x07\n"
	want := "google version v1.0.7\nLoading hostlist \"C:\\l.txt\"\nwith\ttab\nprogress 100%\ndone!\n"

	f := &vtFilter{}
	var got []byte
	for i := 0; i < len(in); i++ {
		got = append(got, f.feed([]byte{in[i]})...)
	}
	if string(got) != want {
		t.Errorf("получено %q, ожидалось %q", got, want)
	}
}

func TestCommandLine(t *testing.T) {
	got := commandLine(`C:\z\bin\winws2.exe`, []string{`--lua-init=@"C:\my lua\x.lua"`, "--name=A B"})
	want := `C:\z\bin\winws2.exe "--lua-init=@\"C:\my lua\x.lua\"" "--name=A B"`
	if got != want {
		t.Errorf("получено %q, ожидалось %q", got, want)
	}
}

// TestPseudoConsole запускает cmd в псевдоконсоли и проверяет, что вывод
// процесса доходит до канала и очищается от последовательностей терминала.
func TestPseudoConsole(t *testing.T) {
	if err := procCreatePseudoConsole.Find(); err != nil {
		t.Skipf("псевдоконсоль недоступна: %v", err)
	}
	pc, err := newPseudoConsole()
	if err != nil {
		t.Fatal(err)
	}
	defer pc.close()
	if err := pc.start(commandLine(os.Getenv("ComSpec"), []string{"/c", "echo conpty-ok"}), os.TempDir()); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		pump(pc.output, &out)
	}()
	_, _ = windows.WaitForSingleObject(pc.process, windows.INFINITE)
	pc.shutdownConsole()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("вывод псевдоконсоли не закрыт")
	}
	if !strings.Contains(out.String(), "conpty-ok") {
		t.Errorf("вывод: %q", out.String())
	}
}

func TestReadHostReply(t *testing.T) {
	if pid, err := readHostReply(strings.NewReader("PID 1234\n")); err != nil || pid != 1234 {
		t.Errorf("PID: %d, %v", pid, err)
	}
	if _, err := readHostReply(strings.NewReader("ERR CreateProcessW: нет файла\n")); err == nil || !strings.Contains(err.Error(), "CreateProcessW") {
		t.Errorf("ERR: %v", err)
	}
	if _, err := readHostReply(strings.NewReader("")); err == nil {
		t.Error("пустой ответ должен быть ошибкой")
	}
}
