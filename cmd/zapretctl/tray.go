package main

import (
	_ "embed"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	systray "github.com/getlantern/systray"
	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"

	"zapretctl/internal/i18n"
	"zapretctl/internal/winservice"
	"zapretctl/internal/winws"
	"zapretctl/internal/zapret"
)

//go:embed gui_assets/icon.ico
var guiIconICO []byte

// Значки состояния рисует cmd/mkicons: значок программы с цветным кружком.
var (
	//go:embed gui_assets/icon-service.ico
	guiIconService []byte
	//go:embed gui_assets/icon-manual.ico
	guiIconManual []byte
	//go:embed gui_assets/icon-stopped.ico
	guiIconStopped []byte
	//go:embed gui_assets/icon-off.ico
	guiIconOff []byte
)

var trayIcons = map[string][]byte{
	"service": guiIconService, "manual": guiIconManual, "stopped": guiIconStopped, "off": guiIconOff,
}

var (
	guiWebview webview2.WebView
	guiHwnd    uintptr
	trayOK     atomic.Bool
	// windowHidden — окно свёрнуто в трей (не просто закрыто за другими).
	windowHidden atomic.Bool
	// trayStateNow — последнее известное состояние zapret, см. zapretTrayState.
	trayStateNow = guardedString{}
)

// setupTray добавляет иконку в системный трей. Полноценное сворачивание по
// крестику не перехватывается: свернуть окно можно кнопкой/пунктом меню трея,
// «Открыть окно» возвращает его, «Выход» завершает приложение.
func setupTray(w webview2.WebView, lang string) {
	guiWebview = w
	guiHwnd = uintptr(w.Window())
	setNativeLang(lang)
	go systray.Run(trayReady, func() {})
}

// guardedString — строка, которую пишут и читают с разных потоков.
type guardedString struct {
	sync.Mutex
	value string
}

// nativeLang — язык того, что рисует не страница: заголовок окна, меню
// трея, окно первого запуска. Страница опрашивает его и меняет через мост.
var nativeLang guardedString

func currentLang() string {
	nativeLang.Lock()
	defer nativeLang.Unlock()
	return nativeLang.value
}

func currentTrayState() string {
	trayStateNow.Lock()
	defer trayStateNow.Unlock()
	return trayStateNow.value
}

var (
	// trayOpen, trayHide, trayQuit — пункты меню; их русские подписи в том же
	// порядке лежат в traySources.
	trayOpen, trayHide, trayQuit *systray.MenuItem
	traySources                  = [...]string{"Открыть окно", "Свернуть окно", "Выход"}
)

func trayReady() {
	lang := currentLang()
	trayOK.Store(true)
	systray.SetIcon(guiIconICO)
	systray.SetTitle("zapretctl")
	systray.SetTooltip(trayTooltip())
	trayOpen = systray.AddMenuItem(i18n.T(lang, traySources[0]), "")
	trayHide = systray.AddMenuItem(i18n.T(lang, traySources[1]), "")
	systray.AddSeparator()
	trayQuit = systray.AddMenuItem(i18n.T(lang, traySources[2]), "")
	go func() {
		for {
			select {
			case <-trayOpen.ClickedCh:
				showMainWindow()
			case <-trayHide.ClickedCh:
				hideMainWindow()
			case <-trayQuit.ClickedCh:
				if guiWebview != nil {
					guiWebview.Terminate()
				}
				systray.Quit()
				return
			}
		}
	}()
}

// trayStateLoop следит за zapret и показывает его состояние значком и
// подсказкой трея.
func trayStateLoop(l zapret.Layout) {
	prev := ""
	for {
		state := zapretTrayState(l)
		if state != prev {
			prev = state
			setTrayState(state)
		}
		time.Sleep(5 * time.Second)
	}
}

// zapretTrayState: service — служба zapret работает; manual — движок
// запущен вручную; stopped — служба установлена, но ничего не работает;
// off — zapret не запущен и службы нет.
func zapretTrayState(l zapret.Layout) string {
	state, installed, _ := winservice.Query(winservice.Name)
	if installed && strings.EqualFold(state, "RUNNING") {
		return "service"
	}
	if winws.Running() {
		return "manual"
	}
	if installed {
		return "stopped"
	}
	return "off"
}

func trayStateText(state string) string {
	switch state {
	case "service":
		return "служба zapret работает"
	case "manual":
		return "движок запущен вручную"
	case "stopped":
		return "служба zapret не работает"
	}
	return "zapret не запущен"
}

func setTrayState(state string) {
	trayStateNow.Lock()
	trayStateNow.value = state
	trayStateNow.Unlock()
	if !trayOK.Load() {
		return
	}
	systray.SetIcon(trayIcons[state])
	systray.SetTooltip(trayTooltip())
}

func trayTooltip() string {
	lang := currentLang()
	return i18n.Tf(lang, "zapretctl — {0}", i18n.T(lang, trayStateText(currentTrayState())))
}

// setNativeLang запоминает язык окна и меняет заголовок окна и подписи
// трея после смены языка в настройках.
func setNativeLang(lang string) {
	nativeLang.Lock()
	changed := lang != nativeLang.value
	nativeLang.value = lang
	nativeLang.Unlock()
	if !changed {
		return
	}
	if guiWebview != nil {
		guiWebview.SetTitle(i18n.T(lang, "zapretctl — управление zapret"))
	}
	// Без запущенного трея его вызывать нельзя: нет ещё окна с иконкой.
	if !trayOK.Load() {
		return
	}
	systray.SetTooltip(trayTooltip())
	for i, item := range []*systray.MenuItem{trayOpen, trayHide, trayQuit} {
		if item != nil {
			item.SetTitle(i18n.T(lang, traySources[i]))
		}
	}
}

// notifyJobFinished: окно свёрнуто в трей — о закончившейся задаче сообщает
// только уведомление.
func notifyJobFinished(j *guiJob) {
	if !windowHidden.Load() {
		return
	}
	lang := currentLang()
	snap := j.snapshot()
	text, warning := i18n.T(lang, "готово"), false
	switch snap["state"] {
	case "error":
		text, warning = i18n.Tf(lang, "Ошибка: {0}", snap["error"]), true
	case "cancelled":
		text = i18n.T(lang, "отменено")
	}
	trayNotify(i18n.T(lang, snap["title"].(string)), text, warning)
}

// trayNotify показывает уведомление от значка трея. Значок регистрирует
// библиотека systray (окно класса SystrayClass, идентификатор 100):
// уведомление привязывается к нему через Shell_NotifyIcon.
func trayNotify(title, text string, warning bool) {
	if !trayOK.Load() {
		return
	}
	hwnd := trayWindow()
	if hwnd == 0 {
		return
	}
	var nid notifyIconData
	nid.Size = uint32(unsafe.Sizeof(nid))
	nid.Wnd, nid.ID = windows.Handle(hwnd), 100
	nid.Flags = 0x10 | 0x40 | 0x80 // NIF_INFO | NIF_REALTIME | NIF_SHOWTIP
	if warning {
		nid.InfoFlags = 2 // NIIF_WARNING
	} else {
		nid.InfoFlags = 1 // NIIF_INFO
	}
	copyUTF16(nid.InfoTitle[:], title)
	copyUTF16(nid.Info[:], text)
	windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW").Call(
		0x1, // NIM_MODIFY
		uintptr(unsafe.Pointer(&nid)))
}

// trayWindow — окно, которым библиотека systray держит значок, в этом
// процессе. FindWindowW не годится: другая программа с той же библиотекой
// держит окно того же класса, и уведомление уходило бы её значку.
func trayWindow() uintptr {
	traySearch.Lock()
	defer traySearch.Unlock()
	trayFound = 0
	_ = windows.EnumWindows(trayEnumProc, nil)
	return trayFound
}

var (
	// trayFound — окно, найденное trayEnum; traySearch не даёт двум поискам
	// (задачи завершаются из разных горутин) мешать друг другу.
	traySearch sync.Mutex
	trayFound  uintptr
)

var trayEnumProc = syscall.NewCallback(trayEnum)

// trayEnum — callback EnumWindows. Ноль останавливает перебор, единица —
// продолжать.
func trayEnum(hwnd, _ uintptr) uintptr {
	var pid uint32
	windows.GetWindowThreadProcessId(windows.HWND(hwnd), &pid)
	if pid != windows.GetCurrentProcessId() {
		return 1
	}
	class := make([]uint16, 32)
	if _, err := windows.GetClassName(windows.HWND(hwnd), &class[0], int32(len(class))); err != nil ||
		windows.UTF16ToString(class) != "SystrayClass" {
		return 1
	}
	trayFound = hwnd
	return 0
}

// notifyIconData — NOTIFYICONDATAW.
type notifyIconData struct {
	Size                       uint32
	Wnd                        windows.Handle
	ID, Flags, CallbackMessage uint32
	Icon                       windows.Handle
	Tip                        [128]uint16
	State, StateMask           uint32
	Info                       [256]uint16
	Timeout, Version           uint32
	InfoTitle                  [64]uint16
	InfoFlags                  uint32
	GuidItem                   windows.GUID
	BalloonIcon                windows.Handle
}

func copyUTF16(dst []uint16, s string) {
	runes := utf16.Encode([]rune(s))
	if len(runes) > len(dst)-1 {
		runes = runes[:len(dst)-1]
	}
	for i, r := range runes {
		dst[i] = r
	}
}

func showMainWindow() {
	windowHidden.Store(false)
	if guiHwnd == 0 {
		return
	}
	user32 := windows.NewLazySystemDLL("user32.dll")
	show := user32.NewProc("ShowWindow")
	setFg := user32.NewProc("SetForegroundWindow")
	_, _, _ = show.Call(guiHwnd, 9) // SW_RESTORE
	_, _, _ = setFg.Call(guiHwnd)
}

func hideMainWindow() {
	if guiHwnd == 0 {
		return
	}
	windowHidden.Store(true)
	user32 := windows.NewLazySystemDLL("user32.dll")
	show := user32.NewProc("ShowWindow")
	_, _, _ = show.Call(guiHwnd, 0) // SW_HIDE
}
