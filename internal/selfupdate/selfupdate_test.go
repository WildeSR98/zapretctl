package selfupdate

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zapretctl/internal/zapret"
)

func writeTestZip(t *testing.T, files map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "update.zip")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestApplyArchiveAndRollback(t *testing.T) {
	root := t.TempDir()
	layout := zapret.Layout{Root: root, Bin: filepath.Join(root, "bin"), Lists: filepath.Join(root, "lists"), Utils: filepath.Join(root, "utils")}
	for _, d := range []string{layout.Bin, layout.Lists, layout.Utils} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(rel, content string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("general.bat", "old bat")
	write("bin/same.dll", "same content")
	write("lists/list-general.txt", "old list")
	write("lists/list-general-user.txt", "my custom domain")
	write("lists/ipset-all.txt", "my ipset")
	write("utils/check_updates.enabled", "MY SETTING")
	write("zapretctl.json", `{"strategy":"general"}`)

	zipPath := writeTestZip(t, map[string]string{
		"pkg/general.bat":                 "new bat",
		"pkg/bin/same.dll":                "same content",
		"pkg/bin/new.dll":                 "new dll",
		"pkg/lists/list-general.txt":      "new list",
		"pkg/lists/list-general-user.txt": "SHOULD BE SKIPPED",
		"pkg/lists/ipset-all.txt":         "SHOULD BE SKIPPED",
		"pkg/utils/check_updates.enabled": "SHOULD BE SKIPPED",
		"pkg/zapretctl.json":              "SHOULD BE SKIPPED",
		"pkg/utils/new-helper.ps1":        "new helper",
		"pkg/lua/x.lua":                   "lua",
		"pkg/utils/sub/deep.txt":          "deep",
	})
	stats, err := applyArchive(layout, zipPath, "1.0", "2.0")
	if err != nil {
		t.Fatal(err)
	}
	if stats.Copied != 6 || stats.Skipped != 4 {
		t.Fatalf("copied=%d skipped=%d, ожидалось 6 и 4", stats.Copied, stats.Skipped)
	}
	read := func(rel string) string {
		b, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		return string(b)
	}
	if read("general.bat") != "new bat" || read("lists/list-general.txt") != "new list" ||
		read("bin/new.dll") != "new dll" || read("utils/new-helper.ps1") != "new helper" {
		t.Error("новые файлы не применены")
	}
	if read("lists/list-general-user.txt") != "my custom domain" ||
		read("lists/ipset-all.txt") != "my ipset" ||
		read("utils/check_updates.enabled") != "MY SETTING" ||
		!strings.Contains(read("zapretctl.json"), `"strategy":"general"`) {
		t.Error("защищённые пользовательские файлы перезаписаны")
	}
	backupDir, m, err := loadLastManifest(layout)
	if err != nil {
		t.Fatal(err)
	}
	if backupDir != stats.BackupDir || m.From != "1.0" || m.To != "2.0" {
		t.Errorf("manifest: %+v", m)
	}
	for _, rel := range append(m.Overwritten, m.Added...) {
		if rel == "bin/same.dll" {
			t.Error("неизменённый файл не должен попадать в манифест")
		}
	}
	if got, _ := os.ReadFile(filepath.Join(backupDir, "files", "general.bat")); string(got) != "old bat" {
		t.Error("старый general.bat не сохранён в резервной копии")
	}
	if err := restoreManifest(layout, backupDir, m); err != nil {
		t.Fatal(err)
	}
	if read("general.bat") != "old bat" || read("lists/list-general.txt") != "old list" {
		t.Error("rollback не восстановил старые файлы")
	}
	if _, err := os.Stat(filepath.Join(root, "bin", "new.dll")); !os.IsNotExist(err) {
		t.Error("rollback не удалил добавленный файл")
	}
	if read("lists/list-general-user.txt") != "my custom domain" {
		t.Error("пользовательский файл изменён после rollback")
	}
	// Каталоги, в которых обновление оставило только свои файлы, исчезают;
	// utils с другими файлами остаётся.
	for _, d := range []string{"lua", filepath.Join("utils", "sub")} {
		if _, err := os.Stat(filepath.Join(root, d)); !os.IsNotExist(err) {
			t.Errorf("rollback не удалил пустой каталог %s", d)
		}
	}
	if _, err := os.Stat(layout.Utils); err != nil {
		t.Errorf("rollback удалил непустой каталог utils: %v", err)
	}
}

func TestProtectedPath(t *testing.T) {
	blocked := []string{
		"zapretctl.json", "zapretctl/whatever", "lists/list-general-user.txt",
		"lists/ipset-all.txt", "lists/ipset-all.txt.backup", "lists/ipset-auto-user.txt",
		"lists/auto-sites.json", "utils/check_updates.enabled", "utils/game_filter.enabled",
		"utils/logs/x.log", "utils/backups/a", "utils/test results/r.txt",
	}
	for _, p := range blocked {
		if !protectedPath(p) {
			t.Errorf("%s должен быть защищён", p)
		}
	}
	for _, p := range []string{"general.bat", "bin/winws.exe", "lists/list-general.txt", "utils/targets.txt", "lua/x.lua"} {
		if protectedPath(p) {
			t.Errorf("%s не должен быть защищён", p)
		}
	}
}

// TestApplyArchiveFailureKeepsManifest: при сбое посреди наката манифест должен
// быть записан, чтобы rollback-update вернул уже заменённые файлы.
func TestApplyArchiveFailureKeepsManifest(t *testing.T) {
	root := t.TempDir()
	layout := zapret.Layout{Root: root, Bin: filepath.Join(root, "bin"), Lists: filepath.Join(root, "lists"), Utils: filepath.Join(root, "utils")}
	for _, d := range []string{layout.Bin, layout.Lists, layout.Utils} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	old := map[string]string{"general.bat": "old bat", "README.md": "old readme", "bin/engine.dll": "old dll"}
	for rel, content := range old {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Каталог там, где архив ждёт файл: его замена завершится ошибкой.
	if err := os.MkdirAll(filepath.Join(layout.Utils, "blocked.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	zipPath := writeTestZip(t, map[string]string{
		"pkg/general.bat":       "new bat",
		"pkg/README.md":         "new readme",
		"pkg/bin/engine.dll":    "new dll",
		"pkg/utils/blocked.txt": "x",
	})
	_, err := applyArchive(layout, zipPath, "1.0", "2.0")
	if err == nil {
		t.Fatal("ожидалась ошибка: на месте файла каталог")
	}
	applied := 0
	for rel := range old {
		if b, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))); string(b) != old[rel] {
			applied++
		}
	}
	backupDir, m, merr := loadLastManifest(layout)
	if applied == 0 {
		if merr == nil {
			t.Fatal("ничего не заменено — манифест не нужен")
		}
		return
	}
	if merr != nil {
		t.Fatalf("манифест не записан после сбоя: %v", merr)
	}
	if len(m.Overwritten) != applied {
		t.Errorf("в манифесте %d заменённых файлов, на диске — %d", len(m.Overwritten), applied)
	}
	if err := restoreManifest(layout, backupDir, m); err != nil {
		t.Fatal(err)
	}
	for rel := range old {
		if got, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))); string(got) != old[rel] {
			t.Errorf("после отката %s = %q, ожидалось %q", rel, got, old[rel])
		}
	}
}
