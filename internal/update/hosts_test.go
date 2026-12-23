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
	updated := PutHostsBlock(existing, []byte(sampleHostsBlock))
	if HostsNeedsUpdate(updated, []byte(sampleHostsBlock)) {
		t.Error("после добавления блока обновление не требуется")
	}
	// Достаточно только первой и последней непустых строк — как в service.bat.
	partial := []byte("149.154.167.220 my.telegram.org\n162.159.135.232 cdn.discordapp.com\n")
	if HostsNeedsUpdate(partial, []byte(sampleHostsBlock)) {
		t.Error("первая и последняя строки уже есть — обновление не требуется")
	}
}

func TestPutHostsBlock(t *testing.T) {
	existing := []byte("127.0.0.1 localhost") // без перевода строки в конце
	merged := string(PutHostsBlock(existing, []byte(sampleHostsBlock)))
	if !strings.HasPrefix(merged, "127.0.0.1 localhost\r\n") {
		t.Errorf("потеряно начало hosts: %q", merged[:30])
	}
	if !strings.Contains(merged, hostsBegin+"\r\n") {
		t.Error("нет маркера начала блока")
	}
	if !strings.Contains(merged, "149.154.167.220 my.telegram.org\r\n") {
		t.Error("блок не переведён в CRLF")
	}
	if strings.Contains(merged, "\n\n#") {
		t.Error("лишняя пустая строка перед маркером")
	}
}

// TestPutHostsBlockReplacesExisting: повторное применение меняет содержимое
// блока между маркерами, а не дописывает второй блок.
func TestPutHostsBlockReplacesExisting(t *testing.T) {
	first := PutHostsBlock([]byte("127.0.0.1 localhost\n10.0.0.1 after.txt\n"), []byte("1.1.1.1 old.example\n"))
	// Блок всегда в конце файла — дописываем строку после него вручную.
	hosts := append([]byte{}, first...)
	hosts = append(hosts, []byte("10.0.0.2 tail.txt\r\n")...)

	got := string(PutHostsBlock(hosts, []byte("2.2.2.2 new.example\n")))
	if n := strings.Count(got, hostsBegin); n != 1 {
		t.Errorf("блоков в файле: %d, ожидался 1", n)
	}
	if strings.Contains(got, "old.example") {
		t.Errorf("старая запись осталась: %q", got)
	}
	for _, want := range []string{"127.0.0.1 localhost\n", "2.2.2.2 new.example\r\n", "10.0.0.2 tail.txt\r\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("в hosts нет %q: %q", want, got)
		}
	}
	if strings.Index(got, "10.0.0.1 after.txt") > strings.Index(got, hostsBegin) {
		t.Errorf("блок встал не на прежнее место: %q", got)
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
