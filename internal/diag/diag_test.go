package diag

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zapretctl/internal/winservice"
	"zapretctl/internal/zapret"
)

// TestActiveServices читает активные службы через SCM API на службах, которые
// работают в любой Windows. Не требует прав администратора.
func TestActiveServices(t *testing.T) {
	services := activeServices()
	for _, name := range []string{"eventlog", "rpcss"} {
		if _, ok := services[name]; !ok {
			t.Errorf("службы %s нет среди активных (%d записей)", name, len(services))
		}
	}
}

// TestTCPTimestamps: состояние читается из английского сценария netsh.
func TestTCPTimestamps(t *testing.T) {
	if _, err := tcpTimestampsEnabled(); err != nil {
		t.Fatalf("netsh interface tcp dump: %v", err)
	}
}

func TestPathChecks(t *testing.T) {
	for _, p := range []string{`C:\Игры\zapret`, `C:\ЁЖ\zapret`} {
		if !hasCyrillic(p) {
			t.Errorf("hasCyrillic(%q) = false", p)
		}
	}
	if hasCyrillic(`C:\zapret`) {
		t.Error("hasCyrillic: ложное срабатывание")
	}
	if !underDir(`C:\Users\x\OneDrive\zapret`, `C:\Users\x\OneDrive`) ||
		!underDir(`c:\users\X\onedrive\zapret`, `C:\Users\x\OneDrive\`) ||
		underDir(`C:\Users\x\OneDrive2\zapret`, `C:\Users\x\OneDrive`) {
		t.Error("underDir: неверное сравнение путей")
	}
}

// TestRunPathChecks: проверки кириллицы и OneDrive попадают в отчёт.
func TestRunPathChecks(t *testing.T) {
	oneDrive := filepath.Join(t.TempDir(), "OneDrive")
	t.Setenv("OneDrive", oneDrive)
	status := func(root string) map[string]string {
		byID := map[string]string{}
		for _, c := range Run(zapret.Layout{Root: root}) {
			byID[c.ID] = c.Status
		}
		return byID
	}
	byID := status(`C:\Игры\zapret`)
	if byID["cyrillic-path"] != "warn" || byID["onedrive"] != "ok" || byID["tcp-timestamps"] == "" {
		t.Errorf("отчёт: %v", byID)
	}
	if err := os.MkdirAll(filepath.Join(oneDrive, "zapret"), 0o755); err != nil {
		t.Fatal(err)
	}
	if byID := status(filepath.Join(oneDrive, "zapret")); byID["onedrive"] != "fail" || byID["cyrillic-path"] != "ok" {
		t.Errorf("отчёт внутри OneDrive: %v", byID)
	}
}

// TestClearDiscordCache: кэш удаляется без прав администратора, только у
// установленных каналов, прочие файлы не трогаются.
func TestClearDiscordCache(t *testing.T) {
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)
	keep := filepath.Join(appData, "discord", "settings.json")
	for _, p := range []string{keep, filepath.Join(appData, "discordptb", "Cache", "data_0")} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	message, err := Fix("clear-discord-cache")
	if err != nil || !strings.Contains(message, "discordptb") || strings.Contains(message, "discord,") {
		t.Fatalf("итог: %q, %v", message, err)
	}
	if _, err := os.Stat(filepath.Join(appData, "discordptb", "Cache")); !os.IsNotExist(err) {
		t.Error("кэш discordptb не удалён")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Error("файл вне кэша удалён")
	}
	// Остальные действия без администратора отклоняются.
	if !winservice.IsElevated() {
		if _, err := Fix("enable-timestamps"); !errors.Is(err, ErrNeedAdmin) {
			t.Errorf("ожидался ErrNeedAdmin, получено %v", err)
		}
	}
}
