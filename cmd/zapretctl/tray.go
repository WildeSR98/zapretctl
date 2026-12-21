package main

import (
	_ "embed"
	"sync/atomic"

	systray "github.com/getlantern/systray"
	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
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
func setupTray(w webview2.WebView) {
	guiWebview = w
	guiHwnd = uintptr(w.Window())
	go systray.Run(trayReady, func() {})
}

func trayReady() {
	trayOK.Store(true)
	systray.SetIcon(guiIconICO)
	systray.SetTitle("zapretctl")
	systray.SetTooltip("zapretctl — управление zapret")
	mOpen := systray.AddMenuItem("Открыть окно", "")
	mHide := systray.AddMenuItem("Свернуть окно", "")
	systray.AddSeparator()
	mQuit := systray.AddMenuItem("Выход", "")
	go func() {
		for {
			select {
			case <-mOpen.ClickedCh:
				showMainWindow()
			case <-mHide.ClickedCh:
				hideMainWindow()
			case <-mQuit.ClickedCh:
				if guiWebview != nil {
					guiWebview.Terminate()
				}
				systray.Quit()
				return
			}
		}
	}()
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
