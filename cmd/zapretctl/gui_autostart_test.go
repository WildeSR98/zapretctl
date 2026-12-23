package main

import (
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"zapretctl/internal/autostart"
	"zapretctl/internal/settings"
)

// TestSetAutostartAndRecommend: автозапуск пишется во временный раздел Run и
// удаляется оттуда; рекомендация тестов хранится в настройках дистрибутива.
func TestSetAutostartAndRecommend(t *testing.T) {
	l := apiTestLayout(t)

	parent := `Software\zapretctl-test-` + strings.ReplaceAll(t.Name(), "/", "-")
	oldKey := autostart.Key
	autostart.Key = parent + `\Run`
	t.Cleanup(func() {
		registry.DeleteKey(registry.CURRENT_USER, autostart.Key)
		if err := registry.DeleteKey(registry.CURRENT_USER, parent); err != nil {
			t.Errorf("временный раздел %s не удалён: %v", parent, err)
		}
		autostart.Key = oldKey
	})

	if on, _ := autostart.Enabled(); on {
		t.Fatal("автозапуск оказался включён до теста")
	}
	if err := setAutostart(l, true); err != nil {
		t.Fatalf("включение: %v", err)
	}
	if on, _ := autostart.Enabled(); !on {
		t.Fatal("после включения автозапуск не включён")
	}
	if err := setAutostart(l, false); err != nil {
		t.Fatalf("выключение: %v", err)
	}
	if on, _ := autostart.Enabled(); on {
		t.Error("после выключения автозапуск остался включён")
	}

	recommendTests(l, true)
	if cfg, _ := settings.Load(l); !cfg.TestsRecommended {
		t.Error("рекомендация тестов не сохранилась")
	}
	recommendTests(l, false)
	if cfg, _ := settings.Load(l); cfg.TestsRecommended {
		t.Error("рекомендация тестов не снята")
	}
}

// TestNotifyJobFinished: уведомление показывается только для свёрнутого окна
// и не падает без трея.
func TestNotifyJobFinished(t *testing.T) {
	j := &guiJob{Title: "Тесты", State: "done", Err: ""}
	windowHidden.Store(false)
	notifyJobFinished(j) // окно на экране: ничего не происходит
	windowHidden.Store(true)
	notifyJobFinished(j) // трей не запущен: trayNotify молча выходит
	windowHidden.Store(false)
}

// TestTrayWindow: окно трея ищется среди окон своего процесса — окно
// SystrayClass чужого процесса (другая программа на той же библиотеке)
// уведомления не получит.
func TestTrayWindow(t *testing.T) {
	if hwnd := trayWindow(); hwnd != 0 {
		t.Fatalf("без трея нашлось окно %d", hwnd)
	}
	newTestWindow(t, "zapretctl-test-plain")
	tray := newTestWindow(t, "SystrayClass")
	if got := trayWindow(); got != tray {
		t.Errorf("trayWindow() = %d, ожидалось окно SystrayClass %d", got, tray)
	}
}

// newTestWindow создаёт в тестовом процессе скрытое окно класса class.
func newTestWindow(t *testing.T, class string) uintptr {
	t.Helper()
	user32 := windows.NewLazySystemDLL("user32.dll")
	name, _ := windows.UTF16PtrFromString(class)
	inst, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
	wc := struct {
		Size, Style                        uint32
		WndProc                            uintptr
		ClsExtra, WndExtra                 int32
		Instance, Icon, Cursor, Background windows.Handle
		MenuName, ClassName                *uint16
		IconSm                             windows.Handle
	}{
		Size:      80, // sizeof(WNDCLASSEXW)
		WndProc:   user32.NewProc("DefWindowProcW").Addr(),
		Instance:  windows.Handle(inst),
		ClassName: name,
	}
	if atom, _, err := user32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		t.Fatalf("%s: RegisterClassExW: %v", class, err)
	}
	hwnd, _, err := user32.NewProc("CreateWindowExW").Call(
		0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)), // расширение стиля, класс, заголовок
		0, 0, 0, 0, 0, // стиль, x, y, ширина, высота
		0, 0, uintptr(inst), 0) // родитель, меню, модуль, параметр
	if hwnd == 0 {
		t.Fatalf("%s: CreateWindowExW: %v", class, err)
	}
	t.Cleanup(func() { user32.NewProc("DestroyWindow").Call(hwnd) })
	return hwnd
}
