package fakes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFakes: активная заготовка узнаётся по SHA-256 и заменяется выбранной —
// как «Replace Active Fakes» в service.bat.
func TestFakes(t *testing.T) {
	bin := t.TempDir()
	write := func(name, data string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("quic_initial_b.bin", "bbb")
	write("quic_initial_a.bin", "aaa")
	write("tls_clienthello_c.bin", "ccc")
	write("ACTIVE_DISCORD_UDP.bin", "aaa")
	write("ACTIVE_GAME_UDP.bin", "something else")
	write("winws2.exe", "exe") // не .bin
	write("notes.txt", "x")

	info, err := List(bin)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(info.Files))
	for i, f := range info.Files {
		names[i] = f.Name
	}
	if strings.Join(names, ",") != "quic_initial_a,quic_initial_b,tls_clienthello_c" || info.Files[0].Size != 3 || len(info.Files[0].SHA256) != 64 {
		t.Errorf("список: %+v", info.Files)
	}
	if info.Active[Discord] != "quic_initial_a" || info.Active[Game] != "" {
		t.Errorf("активные: %v", info.Active)
	}

	// Имя — с расширением или без, без учёта регистра; возвращается имя из списка.
	if name, err := Set(bin, Game, "Tls_Clienthello_C.BIN"); err != nil || name != "tls_clienthello_c" {
		t.Fatalf("замена: %q, %v", name, err)
	}
	if data, _ := os.ReadFile(filepath.Join(bin, "ACTIVE_GAME_UDP.bin")); string(data) != "ccc" {
		t.Errorf("ACTIVE_GAME_UDP.bin: %q", data)
	}
	if info, _ := List(bin); info.Active[Game] != "tls_clienthello_c" || info.Active[Discord] != "quic_initial_a" {
		t.Errorf("после замены: %v", info.Active)
	}

	if _, err := Set(bin, Discord, "missing"); err == nil {
		t.Error("несуществующая заготовка должна отклоняться")
	}
	if _, err := Set(bin, Discord, "ACTIVE_GAME_UDP"); err == nil {
		t.Error("ACTIVE_* — не заготовка для замены")
	}
	if _, err := Set(bin, "voice", "quic_initial_a"); err == nil {
		t.Error("неизвестный тип должен отклоняться")
	}
	if _, err := List(filepath.Join(bin, "missing")); err == nil {
		t.Error("чтение без каталога bin должно возвращать ошибку")
	}
}
