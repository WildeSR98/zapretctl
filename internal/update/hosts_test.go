package update

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleHostsBlock = "149.154.167.220 my.telegram.org\n" +
	"162.159.138.232 discord.com\n" +
	"162.159.135.232 cdn.discordapp.com\n\n"

func TestHostsNeedsUpdate(t *testing.T) {
	existing := []byte("127.0.0.1 localhost\n::1 localhost\n")
	if !HostsNeedsUpdate(existing, []byte(sampleHostsBlock)) {
		t.Error("без записей блока должно требоваться обновление")
	}
	updated := AppendHostsBlock(existing, []byte(sampleHostsBlock))
	if HostsNeedsUpdate(updated, []byte(sampleHostsBlock)) {
		t.Error("после добавления блока обновление не требуется")
	}
	// Достаточно только первой и последней непустых строк — как в service.bat.
	partial := []byte("149.154.167.220 my.telegram.org\n162.159.135.232 cdn.discordapp.com\n")
	if HostsNeedsUpdate(partial, []byte(sampleHostsBlock)) {
		t.Error("первая и последняя строки уже есть — обновление не требуется")
	}
}

func TestAppendHostsBlock(t *testing.T) {
	existing := []byte("127.0.0.1 localhost") // без перевода строки в конце
	merged := string(AppendHostsBlock(existing, []byte(sampleHostsBlock)))
	if !strings.HasPrefix(merged, "127.0.0.1 localhost\r\n") {
		t.Errorf("потеряно начало hosts: %q", merged[:30])
	}
	if !strings.Contains(merged, "# >>> zapret-discord-youtube hosts (added by zapretctl) >>>\r\n") {
		t.Error("нет маркера начала блока")
	}
	if !strings.Contains(merged, "149.154.167.220 my.telegram.org\r\n") {
		t.Error("блок не переведён в CRLF")
	}
	if strings.Contains(merged, "\n\n#") {
		t.Error("лишняя пустая строка перед маркером")
	}
}

func TestApplyHostsBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	original := []byte("127.0.0.1 localhost\n")
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}
	backup, err := ApplyHosts(path, []byte(sampleHostsBlock))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(backup); string(got) != string(original) {
		t.Errorf("резервная копия не совпадает с оригиналом: %q", got)
	}
	if got, _ := os.ReadFile(path); !strings.Contains(string(got), "162.159.135.232 cdn.discordapp.com") {
		t.Errorf("блок не записан: %q", got)
	}
}

func TestLocalVersion(t *testing.T) {
	dir := t.TempDir()
	bat := "set \"LOCAL_VERSION=1.9.9c\"\r\n"
	if err := os.WriteFile(filepath.Join(dir, "service.bat"), []byte(bat), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := LocalVersion(dir)
	if err != nil || got != "1.9.9c" {
		t.Fatalf("LocalVersion: %q, %v", got, err)
	}
}
