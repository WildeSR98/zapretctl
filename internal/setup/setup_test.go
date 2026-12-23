package setup

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zapretctl/internal/update"
	"zapretctl/internal/zapret"
)

func makeZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, data := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestPlan(t *testing.T) {
	home := t.TempDir()
	t.Setenv(HomeEnv, home)
	info, err := Plan("")
	if err != nil || info.Root != filepath.Join(home, "zapret") || info.Home != home {
		t.Fatalf("план по умолчанию: %+v, %v", info, err)
	}
	custom := filepath.Join(t.TempDir(), "distro")
	if info, err = Plan("  " + custom + " "); err != nil || info.Root != custom {
		t.Errorf("своя папка: %+v, %v", info, err)
	}
	if _, err := Plan(`relative\path`); err == nil {
		t.Error("относительный путь должен отклоняться")
	}
}

func TestExtractDistro(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "rel.zip")
	os.WriteFile(archive, makeZip(t, map[string][]byte{
		"zapret-discord-youtube-9.9.9/":              nil,
		"zapret-discord-youtube-9.9.9/bin/":          nil,
		"zapret-discord-youtube-9.9.9/bin/winws.exe": []byte("engine"),
		"zapret-discord-youtube-9.9.9/lists/a.txt":   []byte("1.2.3.4\n"),
		"zapret-discord-youtube-9.9.9/general.bat":   []byte("@echo off\r\n"),
	}), 0o644)
	dest := t.TempDir()
	n, err := extractDistro(archive, dest)
	if err != nil || n != 3 {
		t.Fatalf("распаковано %d файлов, ошибка %v", n, err)
	}
	for _, want := range []string{`bin\winws.exe`, `lists\a.txt`, `general.bat`} {
		if !fileExists(filepath.Join(dest, want)) {
			t.Errorf("нет %s", want)
		}
	}
	if fileExists(filepath.Join(dest, "zapret-discord-youtube-9.9.9")) {
		t.Error("каталог верхнего уровня не снят")
	}

	// Путь за пределами каталога распаковки отвергается.
	bad := filepath.Join(t.TempDir(), "bad.zip")
	os.WriteFile(bad, makeZip(t, map[string][]byte{
		"zapret-discord-youtube-9.9.9/../evil.txt": []byte("x"),
	}), 0o644)
	if _, err := extractDistro(bad, dest); err == nil {
		t.Error("ожидалась ошибка для пути с ..")
	}
}

// TestInstall: установка скачивает релиз с «GitHub», распаковывает его в
// папку по умолчанию, создаёт пользовательские списки, переносит файлы
// программы и оставляет указатель на дистрибутив.
func TestInstall(t *testing.T) {
	home := t.TempDir()
	t.Setenv(HomeEnv, home)
	t.Setenv("APPDATA", t.TempDir()) // ярлык — во временное меню «Пуск»
	srcDir := t.TempDir()
	for _, name := range ExeNames {
		if err := os.WriteFile(filepath.Join(srcDir, name), []byte("exe "+name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldExeDir := exeDir
	exeDir = func() (string, error) { return srcDir, nil }
	t.Cleanup(func() { exeDir = oldExeDir })

	archive := makeZip(t, map[string][]byte{
		"zapret-discord-youtube-9.9.9/bin/winws.exe":       []byte("engine"),
		"zapret-discord-youtube-9.9.9/general.bat":         []byte("@echo off\r\n"),
		"zapret-discord-youtube-9.9.9/lists/ipset-all.txt": []byte("1.1.1.1\n"),
	})
	sum := sha256.Sum256(archive)
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/distro.zip", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(archive) })
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "9.9.9",
			"assets": []map[string]any{{
				"name": "zapret-discord-youtube-9.9.9.zip", "size": len(archive),
				"browser_download_url": srv.URL + "/distro.zip", "digest": "sha256:" + hex.EncodeToString(sum[:]),
			}},
		})
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	oldAPI := update.ReleaseAPIURL
	update.ReleaseAPIURL = srv.URL + "/releases/latest"
	t.Cleanup(func() { update.ReleaseAPIURL = oldAPI })

	var log []string
	info, err := Install(context.Background(), "", func(format string, args ...any) {
		log = append(log, strings.TrimSpace(fmt.Sprintf(format, args...)))
	}, nil)
	if err != nil {
		t.Fatalf("Install: %v\n%s", err, strings.Join(log, "\n"))
	}
	root := filepath.Join(home, "zapret")
	if info.Root != root || info.Home != home || info.Tag != "9.9.9" || !info.MovingExes {
		t.Errorf("итог: %+v", info)
	}
	if !fileExists(filepath.Join(root, "bin", "winws.exe")) || !fileExists(filepath.Join(root, "lists", "list-general-user.txt")) {
		t.Error("дистрибутив не распакован или пользовательские списки не созданы")
	}
	for _, name := range ExeNames {
		if fileExists(filepath.Join(srcDir, name)) {
			t.Errorf("%s остался в прежней папке", name)
		}
		if data, _ := os.ReadFile(filepath.Join(home, name)); string(data) != "exe "+name {
			t.Errorf("%s не перенесён: %q", name, data)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(home, zapret.RootFile)); strings.TrimSpace(string(data)) != root {
		t.Errorf("указатель на дистрибутив: %q", data)
	}
	if data, _ := os.ReadFile(info.Shortcut); len(data) == 0 {
		t.Errorf("ярлык не создан: %q\n%s", info.Shortcut, strings.Join(log, "\n"))
	}
	if exe, _ := LaunchExe(info); exe != filepath.Join(home, "zapretctl-gui.exe") {
		t.Errorf("перезапуск: %q", exe)
	}

	// В непустую папку ставить нельзя.
	if _, err := Install(context.Background(), "", nil, nil); err == nil || !strings.Contains(err.Error(), "не пуста") {
		t.Errorf("ожидалась ошибка про непустую папку, получено %v", err)
	}
}
