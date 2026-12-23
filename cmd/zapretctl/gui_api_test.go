package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"zapretctl/internal/settings"
	"zapretctl/internal/setup"
	"zapretctl/internal/update"
	"zapretctl/internal/zapret"
)

func apiTestLayout(t *testing.T) zapret.Layout {
	t.Helper()
	root := t.TempDir()
	l := zapret.Layout{Root: root, Bin: filepath.Join(root, "bin"), Lists: filepath.Join(root, "lists"), Utils: filepath.Join(root, "utils")}
	for _, d := range []string{l.Bin, l.Lists, l.Utils} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	bat := "@echo off\r\nstart \"zapret: %~n0\" /min \"%BIN%winws.exe\" --wf-tcp=80,443 --wf-udp=443 --dpi-desync=multisplit --hostlist=\"%LISTS%list-general-user.txt\"\r\n"
	if err := os.WriteFile(filepath.Join(root, "general.bat"), []byte(bat), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.Lists, "list-general-user.txt"), []byte("# comment\r\ndomain.example.abc\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return l
}

type apiResponse struct {
	OK    bool            `json:"ok"`
	Error string          `json:"error"`
	Code  string          `json:"code"`
	Data  json.RawMessage `json:"data"`
}

func callAPI(t *testing.T, app *guiApp, method, payload string) apiResponse {
	t.Helper()
	var r apiResponse
	if err := json.Unmarshal([]byte(app.handle(method, payload)), &r); err != nil {
		t.Fatalf("%s: ответ не JSON: %v", method, err)
	}
	return r
}

func TestHandleStrategiesAndSettings(t *testing.T) {
	l := apiTestLayout(t)
	app := newGUIApp(l)
	r := callAPI(t, app, "strategies", "")
	if !r.OK {
		t.Fatalf("strategies: %s", r.Error)
	}
	var list []strategyInfo
	if err := json.Unmarshal(r.Data, &list); err != nil || len(list) != 1 || list[0].Name != "general" {
		t.Fatalf("стратегии: %+v, %v", list, err)
	}
	if list[0].Summary == "" {
		t.Error("пустое описание стратегии")
	}
	r = callAPI(t, app, "dump", `{"name":"general"}`)
	if !r.OK {
		t.Fatalf("dump: %s", r.Error)
	}
	r = callAPI(t, app, "unknown-method", "")
	if r.OK {
		t.Error("неизвестный метод должен возвращать ошибку")
	}
	r = callAPI(t, app, "get-settings", "")
	if !r.OK {
		t.Fatalf("get-settings: %s", r.Error)
	}
	s := settings.Default()
	s.Theme = "light"
	s.TestWorkers = 3
	b, _ := json.Marshal(map[string]any{"settings": s})
	if r = callAPI(t, app, "set-settings", string(b)); !r.OK {
		t.Fatalf("set-settings: %s", r.Error)
	}
	got, err := settings.Load(l)
	if err != nil || got.Theme != "light" || got.TestWorkers != 3 {
		t.Errorf("настройки не сохранились: %+v, %v", got, err)
	}
	if r = callAPI(t, app, "set-filter", `{"kind":"game","value":"tcp"}`); !r.OK {
		t.Fatalf("set-filter: %s", r.Error)
	}
	tcp, udp, _ := l.GameFilter()
	if tcp != zapret.FullPortRange || udp != zapret.NoPorts {
		t.Errorf("Game Filter: %s/%s", tcp, udp)
	}
	if r = callAPI(t, app, "set-filter", `{"kind":"ipset","value":"loaded"}`); r.OK {
		// без .backup переключение any → loaded обязано вернуть ошибку
		t.Error("ожидалась ошибка переключения ipset без резервной копии")
	}
	r = callAPI(t, app, "auto-history", "")
	if !r.OK || string(r.Data) != "null" {
		t.Errorf("auto-history: ok=%v data=%s err=%s", r.OK, r.Data, r.Error)
	}
}

func TestHandleLogTailEmpty(t *testing.T) {
	l := apiTestLayout(t)
	app := newGUIApp(l)
	r := callAPI(t, app, "log-tail", "")
	if !r.OK {
		t.Fatalf("log-tail: %s", r.Error)
	}
}

// TestHandleSetupMode: без дистрибутива окно отдаёт статус первой настройки,
// остальные методы и действия недоступны, а установка идёт фоновой задачей.
func TestHandleSetupMode(t *testing.T) {
	home := t.TempDir()
	t.Setenv(setup.HomeEnv, home)
	app := newGUIApp(zapret.Layout{})
	r := callAPI(t, app, "status", "")
	if !r.OK || !strings.Contains(string(r.Data), `"setup":true`) ||
		!strings.Contains(string(r.Data), `"root":`+jsonString(filepath.Join(home, "zapret"))) ||
		!strings.Contains(string(r.Data), `"movingExes":true`) {
		t.Fatalf("status: ok=%v data=%s err=%s", r.OK, r.Data, r.Error)
	}
	// Язык окна первого запуска zapretctl запоминает и отдаёт в статусе.
	t.Cleanup(func() { setNativeLang("") })
	if r = callAPI(t, app, "set-settings", `{"settings":{"lang":"en"}}`); !r.OK ||
		!strings.Contains(string(r.Data), `"lang":"en"`) {
		t.Fatalf("set-settings без дистрибутива: ok=%v data=%s err=%s", r.OK, r.Data, r.Error)
	}
	if r = callAPI(t, app, "status", ""); !strings.Contains(string(r.Data), `"lang":"en"`) {
		t.Errorf("status после смены языка: %s", r.Data)
	}
	for _, call := range [][2]string{
		{"strategies", ""}, {"get-settings", ""}, {"diagnose", ""}, {"reports", ""},
		{"action", `{"type":"uninstall"}`}, {"action", `{"type":"self-update"}`},
	} {
		if r = callAPI(t, app, call[0], call[1]); r.OK {
			t.Errorf("%s(%s) без дистрибутива должен возвращать ошибку", call[0], call[1])
		}
	}
	// Относительная папка отклоняется внутри задачи установки.
	if r = callAPI(t, app, "action", `{"type":"setup","root":"relative\\path"}`); !r.OK {
		t.Fatalf("setup: %s", r.Error)
	}
	if job := waitJobDone(t, app); !strings.Contains(job, "не похожа на путь") {
		t.Errorf("относительная папка должна отклоняться: %s", job)
	}

	// Установка падает на скачивании: адрес релизов подменён на недоступный.
	oldAPI := update.ReleaseAPIURL
	update.ReleaseAPIURL = "http://127.0.0.1:1/releases/latest"
	t.Cleanup(func() { update.ReleaseAPIURL = oldAPI })
	if r = callAPI(t, app, "action", `{"type":"setup"}`); !r.OK {
		t.Fatalf("setup: %s", r.Error)
	}
	if job := waitJobDone(t, app); !strings.Contains(job, `"state":"error"`) {
		t.Errorf("задня установки должна завершиться ошибкой: %s", job)
	}

	// Когда дистрибутив найден, установка недоступна.
	if r = callAPI(t, newGUIApp(apiTestLayout(t)), "action", `{"type":"setup"}`); r.OK {
		t.Error("setup при установленном дистрибутиве должен возвращать ошибку")
	}
}

// waitJobDone ждёт окончания фоновой задачи и возвращает её JSON.
func waitJobDone(t *testing.T, app *guiApp) string {
	t.Helper()
	for i := 0; i < 200; i++ {
		data := string(callAPI(t, app, "job", "").Data)
		if strings.Contains(data, `"state":"error"`) || strings.Contains(data, `"state":"done"`) {
			return data
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("задача не завершилась за 10 секунд")
	return ""
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
