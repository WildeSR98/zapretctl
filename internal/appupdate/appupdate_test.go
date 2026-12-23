package appupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zapretctl/internal/zapret"
)

func TestIsNewer(t *testing.T) {
	cases := []struct {
		latest, current string
		want            bool
		wantErr         bool
	}{
		{"0.3.1", "0.3.0", true, false},
		{"0.3.0", "0.3.1", false, false},
		{"0.3.1", "0.3.1", false, false},
		{"0.4.0", "0.3.9", true, false},
		{"1.0.0", "0.9.9", true, false},
		{"0.3.10", "0.3.9", true, false},
		{"0.3", "0.3.1", false, true},
		{"0.3.1-beta", "0.3.1", false, true},
		{"0.03.1", "0.3.0", false, true},
	}
	for _, c := range cases {
		got, err := IsNewer(c.latest, c.current)
		if got != c.want || (err != nil) != c.wantErr {
			t.Errorf("IsNewer(%q, %q) = %v, %v; ожидалось %v, ошибка=%v", c.latest, c.current, got, err, c.want, c.wantErr)
		}
	}
}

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

// fakeGitHub отдаёт «релиз» с архивом и подменяет каталог программы и проверку
// версии скачанного exe.
func fakeGitHub(t *testing.T, archive []byte, digest, stagedVersion string) (dir string, layout zapret.Layout) {
	t.Helper()
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/zapretctl-0.3.1-windows-amd64.zip", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	})
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v0.3.1",
			"assets": []map[string]any{{
				"name":                 "zapretctl-0.3.1-windows-amd64.zip",
				"size":                 len(archive),
				"browser_download_url": srv.URL + "/zapretctl-0.3.1-windows-amd64.zip",
				"digest":               digest,
			}},
		})
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	dir = t.TempDir()
	for name, data := range map[string]string{"zapretctl.exe": "old cli 0.3.0", "zapretctl-gui.exe": "old gui 0.3.0"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldAPI, oldExeDir, oldRun := releaseAPIURL, exeDir, runVersion
	releaseAPIURL = srv.URL + "/releases/latest"
	exeDir = func() (string, error) { return dir, nil }
	runVersion = func(exe string) (string, error) {
		data, err := os.ReadFile(exe)
		if err != nil {
			return "", err
		}
		if string(data) != "new cli 0.3.1" {
			return "", errors.New("проверен не тот файл")
		}
		return "zapretctl " + stagedVersion, nil
	}
	t.Cleanup(func() { releaseAPIURL, exeDir, runVersion = oldAPI, oldExeDir, oldRun })
	return dir, zapret.Layout{Utils: t.TempDir()}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestInstallAndRollback: обновление сверяет digest и версию скачанного exe,
// заменяет файлы и хранит прежнюю версию; откат возвращает её.
func TestInstallAndRollback(t *testing.T) {
	archive := makeZip(t, map[string][]byte{
		"zapretctl.exe":     []byte("new cli 0.3.1"),
		"zapretctl-gui.exe": []byte("new gui 0.3.1"),
		"SHA256SUMS.txt":    []byte("sums"),
		"sub/zapretctl.exe": []byte("вложенный файл не берём"),
	})
	sum := sha256.Sum256(archive)
	dir, layout := fakeGitHub(t, archive, "sha256:"+hex.EncodeToString(sum[:]), "0.3.1")
	ctx := context.Background()

	res, err := Install(ctx, layout, "0.3.0", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.From != "0.3.0" || res.To != "0.3.1" {
		t.Errorf("результат: %+v", res)
	}
	if got := readFile(t, filepath.Join(dir, "zapretctl.exe")); got != "new cli 0.3.1" {
		t.Errorf("cli не заменён: %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "zapretctl-gui.exe")); got != "new gui 0.3.1" {
		t.Errorf("gui не заменён: %q", got)
	}
	backup := filepath.Join(layout.Utils, "backups", "zapretctl")
	if got := readFile(t, filepath.Join(backup, "zapretctl.exe")); got != "old cli 0.3.0" {
		t.Errorf("резервная копия: %q", got)
	}
	if got := readFile(t, filepath.Join(backup, "version.txt")); got != "0.3.0\n" {
		t.Errorf("версия в копии: %q", got)
	}
	if !CanRollback(layout) {
		t.Error("откат недоступен после обновления")
	}
	if _, err := os.Stat(filepath.Join(layout.Utils, "updates", "zapretctl-0.3.1")); err == nil {
		t.Error("каталог распаковки не удалён")
	}

	if _, err := Install(ctx, layout, "0.3.1", nil); !errors.Is(err, ErrAlreadyLatest) {
		t.Errorf("ожидалось ErrAlreadyLatest, получено %v", err)
	}

	res, err = Rollback(layout, "0.3.1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.From != "0.3.1" || res.To != "0.3.0" {
		t.Errorf("результат отката: %+v", res)
	}
	if got := readFile(t, filepath.Join(dir, "zapretctl.exe")); got != "old cli 0.3.0" {
		t.Errorf("cli не возвращён: %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "zapretctl-gui.exe")); got != "old gui 0.3.0" {
		t.Errorf("gui не возвращён: %q", got)
	}
	// Повторный откат вернёт новую версию обратно.
	if got := readFile(t, filepath.Join(backup, "version.txt")); got != "0.3.1\n" {
		t.Errorf("версия в копии после отката: %q", got)
	}
}

// TestInstallRejects: без digest и при несовпадении версии скачанного exe
// файлы программы остаются нетронутыми.
func TestInstallRejects(t *testing.T) {
	archive := makeZip(t, map[string][]byte{"zapretctl.exe": []byte("new cli 0.3.1")})
	sum := sha256.Sum256(archive)
	cases := []struct{ name, digest, version, wantErr string }{
		{"нет digest", "", "0.3.1", "digest"},
		{"не совпадает", "sha256:" + strings.Repeat("0", 64), "0.3.1", "не совпадает"},
		{"другая версия", "sha256:" + hex.EncodeToString(sum[:]), "9.9.9", "9.9.9"},
	}
	for _, c := range cases {
		dir, layout := fakeGitHub(t, archive, c.digest, c.version)
		_, err := Install(context.Background(), layout, "0.3.0", nil)
		if err == nil || !strings.Contains(err.Error(), c.wantErr) {
			t.Errorf("%s: ожидалась ошибка с %q, получено %v", c.name, c.wantErr, err)
		}
		if got := readFile(t, filepath.Join(dir, "zapretctl.exe")); got != "old cli 0.3.0" {
			t.Errorf("%s: cli затёрт: %q", c.name, got)
		}
		if got := readFile(t, filepath.Join(dir, "zapretctl-gui.exe")); got != "old gui 0.3.0" {
			t.Errorf("%s: gui затёрт: %q", c.name, got)
		}
	}
}

// TestRollbackWithoutBackup: без резервной копии откат сообщает об этом.
func TestRollbackWithoutBackup(t *testing.T) {
	dir, layout := fakeGitHub(t, nil, "", "0.3.1")
	if _, err := Rollback(layout, "0.3.0", nil); !errors.Is(err, ErrNoBackup) {
		t.Errorf("ожидалось ErrNoBackup, получено %v", err)
	}
	if got := readFile(t, filepath.Join(dir, "zapretctl.exe")); got != "old cli 0.3.0" {
		t.Errorf("cli изменён: %q", got)
	}
}
