package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"

	"zapretctl/internal/appupdate"
	"zapretctl/internal/i18n"
	"zapretctl/internal/settings"
	"zapretctl/internal/zapret"
)

//go:embed gui_assets/index.html
var guiIndexHTML string

//go:embed gui_assets/style.css
var guiCSS string

//go:embed gui_assets/app.js
var guiJS string

// guiMutex удерживается, пока открыто окно; нужен для single-instance.
var guiMutex windows.Handle

func acquireGuiMutex() bool {
	name, err := windows.UTF16PtrFromString(`Local\zapretctl-gui`)
	if err != nil {
		return true
	}
	h, err := windows.CreateMutex(nil, false, name)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		// Не мешаем работе, если проверка единственности недоступна.
		return true
	}
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(h)
		return false
	}
	guiMutex = h
	return true
}

// runGUI открывает окно WebView2. Вся логика общается с интерфейсом через
// привязанную функцию zret(method, payload) -> JSON; ни HTTP-сервер, ни
// TCP-порт не создаются.
func runGUI(layout zapret.Layout) {
	// Настройки окна: язык — из них, до первой настройки — язык Windows.
	cfg := settings.Default()
	if layout.Root != "" {
		if s, err := settings.Load(layout); err == nil {
			cfg = s
		}
	}
	lang := cfg.Lang
	if !acquireGuiMutex() {
		showMessageBox(i18n.T(lang, "zapretctl уже запущен.\nЗакройте уже открытое окно."))
		return
	}
	title := i18n.T(lang, "zapretctl — управление zapret")
	dataDir := guiDataDir(layout)
	if dataDir == "" {
		showMessageBox(i18n.T(lang, "Не удалось создать каталог данных WebView2 ни в LOCALAPPDATA, ни во временной папке."))
		return
	}
	// Окно, которое стартует свёрнутым в трей, не показывается вовсе — иначе
	// оно мигнуло бы перед сворачиванием.
	startHidden := cfg.StartHidden
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		DataPath:  dataDir,
		// Мост на Go открыт только странице zapretctl; CSP — в ней самой.
		TrustedSource: trustedPageSource,
		WindowOptions: webview2.WindowOptions{
			Title:  title,
			Width:  1180,
			Height: 800,
			Center: true,
			// 1 — идентификатор иконки в ресурсах exe (cmd/zapretctl/winres);
			// в сборке без ресурсов остаётся системная иконка.
			IconId: 1,
			Hidden: startHidden,
		},
	})
	if w == nil {
		showMessageBox(i18n.T(lang, "Не удалось запустить WebView2.\nУбедитесь, что установлен Microsoft Edge WebView2 Runtime."))
		return
	}
	defer w.Destroy()
	if startHidden {
		// Скрытое окно возвращает только трей: не поднялся — показать окно.
		windowHidden.Store(true)
		time.AfterFunc(5*time.Second, func() {
			if !trayOK.Load() {
				showMainWindow()
			}
		})
	}

	app := newGUIApp(layout)
	setupTray(w, lang)
	go trayStateLoop(layout)
	// Файлы *.old.exe остаются от самообновления, пока их кто-то выполняет.
	appupdate.CleanOld()
	// Без дистрибутива окно показывает первую настройку: обновлять ещё нечего.
	if layout.Root != "" {
		go app.selfUpdateLoop()
	}
	if err := w.Bind("zret", app.handle); err != nil {
		showMessageBox(i18n.T(lang, "Не удалось подключить интерфейс к Go-коду:\n") + err.Error())
		return
	}
	w.SetTitle(title)
	w.SetHtml(guiPageHTML())
	w.Run()
}

// guiPageHTML собирает страницу окна: разметка + стили + скрипт + словарь.
// Скриптам выдаётся одноразовый nonce: CSP не даст исполниться ничему, кроме
// скриптов zapretctl, даже если чужой текст попадёт в разметку.
func guiPageHTML() string {
	html := strings.Replace(guiIndexHTML, "/*{{CSS}}*/", guiCSS, 1)
	html = strings.Replace(html, "/*{{JS}}*/", guiJS, 1)
	html = strings.Replace(html, "/*{{I18N}}*/", guiI18nJSON, 1)
	nonce := make([]byte, 16)
	rand.Read(nonce)
	token := hex.EncodeToString(nonce)
	html = strings.ReplaceAll(html, "{{CSP_NONCE}}", token)
	return strings.ReplaceAll(html, "<script>", `<script nonce="`+token+`">`)
}

// trustedPageSource — окно показывает один документ, загруженный самим
// zapretctl через SetHtml. WebView2 открывает его как data:-адрес, а мост
// затем вызывается из документа about:blank. Другие адреса — ссылка,
// перетащенный в окно файл — не загружаются, и их сообщения мосту не доходят.
func trustedPageSource(uri string) bool {
	return uri == "about:blank" || strings.HasPrefix(uri, "data:text/html")
}

// guiI18nJSON — английский словарь интерфейса для страницы (internal/i18n).
var guiI18nJSON = func() string {
	b, _ := json.Marshal(i18n.English())
	return string(b)
}()

// relaunchElevated перезапускает это же приложение с правами администратора
// (UAC-запрос). Возвращает управление только при ошибке запуска.
func relaunchElevated(layout zapret.Layout) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	params := "gui"
	if layout.Root != "" {
		params = "--root " + syscall.EscapeArg(layout.Root) + " " + params
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(exe)
	par, _ := windows.UTF16PtrFromString(params)
	dir, _ := windows.UTF16PtrFromString(filepath.Dir(exe))

	// Отпускаем mutex, иначе повышенный экземпляр решит, что приложение уже открыто.
	if guiMutex != 0 {
		_ = windows.CloseHandle(guiMutex)
		guiMutex = 0
	}
	shell32 := windows.NewLazySystemDLL("shell32.dll")
	proc := shell32.NewProc("ShellExecuteW")
	ret, _, callErr := proc.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)),
		uintptr(unsafe.Pointer(par)), uintptr(unsafe.Pointer(dir)), 1) // SW_SHOWNORMAL
	if ret <= 32 {
		// Запуск не удался — возвращаем mutex, чтобы текущее окно осталось единственным.
		if h, e := windows.CreateMutex(nil, false, mustUTF16(`Local\zapretctl-gui`)); e == nil {
			guiMutex = h
		}
		return fmt.Errorf("ShellExecuteW вернул %d: %v", ret, callErr)
	}
	// Старый экземпляр закрывается, чтобы не осталось двух окон.
	time.AfterFunc(700*time.Millisecond, func() { os.Exit(0) })
	return nil
}

func mustUTF16(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

// relaunch запускает новый экземпляр программы exe с args и завершает
// текущий. Права наследуются.
func relaunch(exe string, args []string) error {
	// Отпускаем mutex, иначе новый экземпляр решит, что приложение уже открыто.
	if guiMutex != 0 {
		_ = windows.CloseHandle(guiMutex)
		guiMutex = 0
	}
	// HideWindow здесь не годится: со флагом STARTF_USESHOWWINDOW первый вызов
	// ShowWindow нового окна использует его значение, и окно осталось бы скрытым.
	relaunch := exec.Command(exe, args...)
	relaunch.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	if err := relaunch.Start(); err != nil {
		if h, e := windows.CreateMutex(nil, false, mustUTF16(`Local\zapretctl-gui`)); e == nil {
			guiMutex = h
		}
		return err
	}
	_ = relaunch.Process.Release()
	time.AfterFunc(700*time.Millisecond, func() { os.Exit(0) })
	return nil
}

// relaunchGUI запускает новый экземпляр окна после самообновления — файлы
// программы уже заменены.
func relaunchGUI(layout zapret.Layout) error {
	exe, args, err := guiLaunch(layout.Root)
	if err != nil {
		return err
	}
	return relaunch(exe, args)
}

// guiLaunch — exe и аргументы, которыми открывается окно дистрибутива root:
// GUI-сборка без команды, рядом с консольной — она сама.
func guiLaunch(root string) (exe string, args []string, err error) {
	exe, err = os.Executable()
	if err != nil {
		return "", nil, err
	}
	args = []string{"--root", root}
	if guiExe := filepath.Join(filepath.Dir(exe), "zapretctl-gui.exe"); fileExists(guiExe) {
		return guiExe, args, nil
	}
	return exe, append(args, "gui"), nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// guiDataDir выбирает первый доступный для записи каталог данных WebView2.
// На некоторых машинах запись в LOCALAPPDATA для стороннего exe запрещена
// политикой безопасности, поэтому есть запасные варианты.
func guiDataDir(layout zapret.Layout) string {
	var candidates []string
	if v := os.Getenv("ZAPRETCTL_WEBVIEW_DATA"); v != "" {
		candidates = append(candidates, v)
	}
	// Сначала пробуем папку рядом с zapret: она точно доступна на запись при
	// портативной установке и не зависит от политик для LOCALAPPDATA. До
	// первой настройки дистрибутива нет — берём каталог в профиле.
	if layout.Utils != "" {
		candidates = append(candidates, filepath.Join(layout.Utils, "webview2"))
	}
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		candidates = append(candidates, filepath.Join(v, "zapretctl", "webview2"))
	}
	if v := os.Getenv("APPDATA"); v != "" {
		candidates = append(candidates, filepath.Join(v, "zapretctl", "webview2"))
	}
	candidates = append(candidates, filepath.Join(os.TempDir(), "zapretctl", "webview2"))
	for _, dir := range candidates {
		if err := os.MkdirAll(dir, 0o755); err == nil {
			return dir
		}
	}
	return ""
}

func showMessageBox(text string) {
	user32 := windows.NewLazySystemDLL("user32.dll")
	mb := user32.NewProc("MessageBoxW")
	title, _ := windows.UTF16PtrFromString("zapretctl")
	body, _ := windows.UTF16PtrFromString(text)
	_, _, _ = mb.Call(0, uintptr(unsafe.Pointer(body)), uintptr(unsafe.Pointer(title)), 0x10)
}
