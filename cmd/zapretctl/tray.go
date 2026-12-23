package main

import (
	_ "embed"
	"sync"
	"sync/atomic"

	systray "github.com/getlantern/systray"
	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"

	"zapretctl/internal/i18n"
)

//go:embed gui_assets/icon.ico
var guiIconICO []byte

var (
	guiWebview webview2.WebView
	guiHwnd    uintptr
	trayOK     atomic.Bool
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

// nativeLang — язык того, что рисует не страница: заголовок окна, меню
// трея, окно первого запуска. Страница опрашивает его и меняет через мост
// с разных потоков.
type langState struct {
	sync.Mutex
	value string
}

var nativeLang langState

func currentLang() string {
	nativeLang.Lock()
	defer nativeLang.Unlock()
	return nativeLang.value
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
	systray.SetTooltip(i18n.T(lang, "zapretctl — управление zapret"))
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
	systray.SetTooltip(i18n.T(lang, "zapretctl — управление zapret"))
	for i, item := range []*systray.MenuItem{trayOpen, trayHide, trayQuit} {
		if item != nil {
			item.SetTitle(i18n.T(lang, traySources[i]))
		}
	}
}

func showMainWindow() {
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
	user32 := windows.NewLazySystemDLL("user32.dll")
	show := user32.NewProc("ShowWindow")
	_, _, _ = show.Call(guiHwnd, 0) // SW_HIDE
}
