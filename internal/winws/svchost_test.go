package winws

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

// serviceTest запускает обработчик службы с движком engine и возвращает его
// каналы команд и состояний и ожидание завершения.
type serviceTest struct {
	handler  *serviceHandler
	requests chan<- svc.ChangeRequest
	status   <-chan svc.Status
	finish   func() (bool, uint32)
}

func runServiceHandler(t *testing.T, engine string, args ...string) serviceTest {
	t.Helper()
	if err := procCreatePseudoConsole.Find(); err != nil {
		t.Skipf("псевдоконсоль недоступна: %v", err)
	}
	requests := make(chan svc.ChangeRequest)
	status := make(chan svc.Status, 16)
	done := make(chan struct{})
	var specific bool
	var exitCode uint32
	h := &serviceHandler{logDir: t.TempDir(), engine: engine, args: args}
	go func() {
		specific, exitCode = h.Execute(nil, requests, status)
		close(done)
	}()
	finish := func() (bool, uint32) {
		t.Helper()
		select {
		case <-done:
			return specific, exitCode
		case <-time.After(20 * time.Second):
			t.Fatal("обработчик службы не завершился")
			return false, 0
		}
	}
	return serviceTest{handler: h, requests: requests, status: status, finish: finish}
}

func expectStatus(t *testing.T, status <-chan svc.Status, want svc.State) svc.Status {
	t.Helper()
	select {
	case s := <-status:
		if s.State != want {
			t.Fatalf("состояние %d, ожидалось %d", s.State, want)
		}
		return s
	case <-time.After(20 * time.Second):
		t.Fatalf("служба не сообщила состояние %d", want)
	}
	return svc.Status{}
}

// TestServiceHandlerStop: служба запускает движок, пишет его вывод в лог и по
// команде Stop завершает движок.
func TestServiceHandlerStop(t *testing.T) {
	sv := runServiceHandler(t, filepath.Join(os.Getenv("SystemRoot"), "System32", "ping.exe"), "-t", "127.0.0.1")

	expectStatus(t, sv.status, svc.StartPending)
	if s := expectStatus(t, sv.status, svc.Running); s.Accepts&svc.AcceptStop == 0 {
		t.Fatal("служба не принимает команду Stop")
	}
	engine, err := windows.OpenProcess(windows.SYNCHRONIZE, false, sv.handler.pid)
	if err != nil {
		t.Fatalf("движок не запущен: %v", err)
	}
	defer windows.CloseHandle(engine)

	// Вывод движка идёт в лог winws-svc-*.log.
	deadline := time.Now().Add(15 * time.Second)
	for !logContains(filepath.Join(sv.handler.logDir, "winws-svc-*.log"), "127.0.0.1") {
		if time.Now().After(deadline) {
			t.Fatal("вывод движка не попал в лог")
		}
		time.Sleep(200 * time.Millisecond)
	}

	sv.requests <- svc.ChangeRequest{Cmd: svc.Interrogate, CurrentStatus: svc.Status{State: svc.Running}}
	expectStatus(t, sv.status, svc.Running)
	sv.requests <- svc.ChangeRequest{Cmd: svc.Stop}
	expectStatus(t, sv.status, svc.StopPending)
	expectStatus(t, sv.status, svc.Stopped)
	if specific, exitCode := sv.finish(); specific || exitCode != 0 {
		t.Errorf("код завершения: %v, %d; ожидалось нормальное завершение", specific, exitCode)
	}
	if r, _ := windows.WaitForSingleObject(engine, 10000); r != windows.WAIT_OBJECT_0 {
		t.Errorf("движок не завершён после остановки службы (ожидание: %d)", r)
	}
}

// TestServiceHandlerEngineExit: движок, завершившийся сам, останавляет службу
// с кодом ошибки.
func TestServiceHandlerEngineExit(t *testing.T) {
	sv := runServiceHandler(t, filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"), "/c", "exit")
	expectStatus(t, sv.status, svc.StartPending)
	expectStatus(t, sv.status, svc.Running)
	expectStatus(t, sv.status, svc.Stopped)
	if specific, exitCode := sv.finish(); !specific || exitCode != 1 {
		t.Errorf("код завершения: %v, %d; ожидался код ошибки 1", specific, exitCode)
	}
}

// TestStartPlainEngine: запасной запуск движка без псевдоконсоли тоже
// останавливается.
func TestStartPlainEngine(t *testing.T) {
	e, err := startPlainEngine(filepath.Join(t.TempDir(), "winws-svc-test.log"),
		filepath.Join(os.Getenv("SystemRoot"), "System32", "ping.exe"), []string{"-t", "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	if e.pid() == 0 {
		t.Fatal("PID движка не определён")
	}
	e.stop()
	select {
	case <-e.done():
	case <-time.After(10 * time.Second):
		t.Fatal("движок не остановлен")
	}
}

func logContains(pattern, text string) bool {
	paths, _ := filepath.Glob(pattern)
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err == nil && strings.Contains(string(data), text) {
			return true
		}
	}
	return false
}
