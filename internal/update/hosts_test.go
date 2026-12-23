package update

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zapretctl/internal/zapret"
)

const sampleHostsBlock = "149.154.167.220 my.telegram.org\n" +
	"162.159.138.232 discord.com\n" +
	"162.159.135.232 cdn.discordapp.com\n\n"

// TestMergeHosts: блок между маркерами сливается с новой версией upstream —
// добавленное пользователем остаётся, удалённое upstream уходит, записи вне
// блока не дублируются.
func TestMergeHosts(t *testing.T) {
	existing := []byte("127.0.0.1 localhost\n::1 localhost\n")

	// Блока ещё нет: весь скачанный блок новый.
	merged, res := MergeHosts(existing, nil, []byte(sampleHostsBlock))
	if !res.Changed || res.Added != 3 || !strings.Contains(string(merged), "162.159.138.232 discord.com") {
		t.Fatalf("первая установка: %+v, %q", res, merged)
	}
	// Записи, уже стоящие в hosts вне блока, повторно не добавляются.
	_, res = MergeHosts([]byte("127.0.0.1 localhost\n162.159.138.232 discord.com\n"), nil, []byte(sampleHostsBlock))
	if res.Added != 2 {
		t.Errorf("записи вне блока продублированы: %+v", res)
	}

	// Блок есть, у него есть пользовательская запись; upstream удалил discord.com.
	upstream := "149.154.167.220 my.telegram.org\n162.159.138.232 discord.com\n"
	withUser := string(PutHostsBlock(existing, []byte(upstream+"10.9.9.9 mine.example\n")))
	next := "149.154.167.220 my.telegram.org\n162.159.135.232 cdn.discordapp.com\n"
	merged, res = MergeHosts([]byte(withUser), []byte(upstream), []byte(next))
	if res.Removed != 1 || res.Kept != 1 || res.Added != 1 {
		t.Fatalf("слияние: %+v", res)
	}
	got := string(merged)
	for _, want := range []string{"127.0.0.1 localhost\n", "10.9.9.9 mine.example\r\n", "162.159.135.232 cdn.discordapp.com\r\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("в hosts нет %q: %q", want, got)
		}
	}
	if strings.Contains(got, "162.159.138.232 discord.com") || strings.Count(got, hostsBegin) != 1 {
		t.Errorf("удалённая upstream запись осталась или блок продублирован: %q", got)
	}
	// Маркеры — не записи: повторное слияние с той же версией ничего не меняет.
	if _, res = MergeHosts(merged, []byte(next), []byte(next)); res.Changed {
		t.Errorf("без изменений upstream блок переписан: %+v", res)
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
	layout := zapret.Layout{Utils: t.TempDir()}
	path := filepath.Join(t.TempDir(), "hosts")
	original := []byte("127.0.0.1 localhost\n")
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}
	backup, res, err := ApplyHosts(layout, path, []byte(sampleHostsBlock))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(backup); string(got) != string(original) {
		t.Errorf("резервная копия не совпадает с оригиналом: %q", got)
	}
	if got, _ := os.ReadFile(path); !res.Changed || !strings.Contains(string(got), "162.159.135.232 cdn.discordapp.com") {
		t.Errorf("блок не записан: %q", got)
	}
	// Скачанная версия запомнена как база; повторное применение ничего не меняет.
	if got, _ := os.ReadFile(HostsBaseFile(layout)); string(got) != sampleHostsBlock {
		t.Errorf("база блока: %q", got)
	}
	before, _ := os.ReadFile(path)
	if _, res, err := ApplyHosts(layout, path, []byte(sampleHostsBlock)); err != nil || res.Changed {
		t.Errorf("повторное применение изменило hosts: %+v, %v", res, err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Errorf("hosts переписан: %q", after)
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
