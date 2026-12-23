package zapret

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tempLayout(t *testing.T) Layout {
	t.Helper()
	root := t.TempDir()
	l := Layout{
		Root:  root,
		Bin:   filepath.Join(root, "bin"),
		Lists: filepath.Join(root, "lists"),
		Utils: filepath.Join(root, "utils"),
	}
	for _, d := range []string{l.Bin, l.Lists, l.Utils} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

func TestGameFilter(t *testing.T) {
	l := tempLayout(t)
	if _, _, st := l.GameFilter(); st != "disabled" {
		t.Fatalf("без файла: %q", st)
	}
	want := map[string][2]string{
		"all": {FullPortRange, FullPortRange},
		"tcp": {FullPortRange, NoPorts},
		"udp": {NoPorts, FullPortRange},
	}
	for mode, w := range want {
		if err := l.SetGameFilter(mode); err != nil {
			t.Fatal(err)
		}
		tcp, udp, _ := l.GameFilter()
		if tcp != w[0] || udp != w[1] {
			t.Errorf("%s: получено %s/%s, ожидалось %s/%s", mode, tcp, udp, w[0], w[1])
		}
	}
	if err := l.SetGameFilter("off"); err != nil {
		t.Fatal(err)
	}
	if _, _, st := l.GameFilter(); st != "disabled" {
		t.Errorf("после off: %q", st)
	}
	if err := l.SetGameFilter("bogus"); err == nil {
		t.Error("ожидалась ошибка для неизвестного режима")
	}
}

func TestIpsetCycle(t *testing.T) {
	l := tempLayout(t)
	list := filepath.Join(l.Lists, "ipset-all.txt")
	backup := list + ".backup"

	// loaded → none: список уезжает в .backup, в файле остаётся заглушка.
	if err := os.WriteFile(list, []byte("1.2.3.4/32\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st := l.IpsetStatus(); st != "loaded" {
		t.Fatalf("статус: %q", st)
	}
	if st, err := l.CycleIpset(); err != nil || st != "none" {
		t.Fatalf("loaded→none: %q, %v", st, err)
	}
	if got, _ := os.ReadFile(list); string(got) != IpsetNoneMarker+"\r\n" {
		t.Errorf("файл в none: %q", got)
	}
	if got, _ := os.ReadFile(backup); string(got) != "1.2.3.4/32\n" {
		t.Errorf("резервная копия: %q", got)
	}

	// none → any: файл пуст.
	if st, err := l.CycleIpset(); err != nil || st != "any" {
		t.Fatalf("none→any: %q, %v", st, err)
	}
	if fi, _ := os.Stat(list); fi.Size() != 0 {
		t.Errorf("файл в any не пуст: %d байт", fi.Size())
	}

	// any → loaded: список возвращается из .backup.
	if st, err := l.CycleIpset(); err != nil || st != "loaded" {
		t.Fatalf("any→loaded: %q, %v", st, err)
	}
	if got, _ := os.ReadFile(list); string(got) != "1.2.3.4/32\n" {
		t.Errorf("восстановленный файл: %q", got)
	}
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Errorf(".backup должен исчезнуть после восстановления: %v", err)
	}
}

func TestIpsetNoBackup(t *testing.T) {
	l := tempLayout(t)
	if err := os.WriteFile(filepath.Join(l.Lists, "ipset-all.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := l.CycleIpset(); err == nil {
		t.Error("any→loaded без .backup должен вернуть ошибку")
	}
}

func TestAutoUpdateToggle(t *testing.T) {
	l := tempLayout(t)
	if l.AutoUpdateCheckEnabled() {
		t.Fatal("по умолчанию должно быть выключено")
	}
	on, err := l.ToggleAutoUpdateCheck()
	if err != nil || !on || !l.AutoUpdateCheckEnabled() {
		t.Fatalf("включение: %v, %v", on, err)
	}
	on, err = l.ToggleAutoUpdateCheck()
	if err != nil || on || l.AutoUpdateCheckEnabled() {
		t.Fatalf("выключение: %v, %v", on, err)
	}
}

// TestEnsureUserLists: пользовательских списков в релизе нет — их нужно
// создать до запуска движка, как это делает service.bat.
func TestEnsureUserLists(t *testing.T) {
	l := tempLayout(t)
	if err := l.EnsureUserLists(); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(l.Lists, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if read("ipset-exclude-user.txt") != IpsetNoneMarker+"\r\n" {
		t.Errorf("ipset-exclude-user.txt: %q", read("ipset-exclude-user.txt"))
	}
	if !strings.HasPrefix(read("list-general-user.txt"), "# Never leave this file empty\r\n") {
		t.Errorf("list-general-user.txt: %q", read("list-general-user.txt"))
	}
	// Повторный вызов не трогает файлы пользователя.
	custom := filepath.Join(l.Lists, "list-exclude-user.txt")
	if err := os.WriteFile(custom, []byte("my.domain\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := l.EnsureUserLists(); err != nil {
		t.Fatal(err)
	}
	if read("list-exclude-user.txt") != "my.domain\r\n" {
		t.Error("существующий пользовательский список перезаписан")
	}
}

// TestMigrateGameFilterRollback: после отката на 1.x game_filter.enabled
// остаётся в формате 2.x («mode=tcp»); 1.x читает первую строку целиком и
// выключает фильтр — файл должен вернуться к старому формату.
func TestMigrateGameFilterRollback(t *testing.T) {
	l := tempLayout(t)
	flagFile := filepath.Join(l.Utils, "game_filter.enabled")
	if err := os.WriteFile(filepath.Join(l.Bin, "winws2.exe"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(flagFile, []byte("mode=tcp\r\ntcp=1024-65535\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// В 2.x файл уже в своём формате — его не трогаем.
	if err := l.MigrateGameFilter(); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(flagFile); string(raw) != "mode=tcp\r\ntcp=1024-65535\r\n" {
		t.Errorf("в 2.x файл изменился: %q", raw)
	}
	// Откат на 1.x: winws2.exe удалён.
	if err := os.Remove(filepath.Join(l.Bin, "winws2.exe")); err != nil {
		t.Fatal(err)
	}
	if _, _, st := l.GameFilter(); st != "disabled" {
		t.Fatalf("до миграции ожидался выключенный фильтр, получено %q", st)
	}
	if err := l.MigrateGameFilter(); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(flagFile); string(raw) != "tcp\r\ntcp=1024-65535\r\n" {
		t.Errorf("после отката: %q", raw)
	}
	if _, udp, st := l.GameFilter(); udp != NoPorts || st != "enabled (TCP)" {
		t.Errorf("GameFilter после отката: UDP %s, %q", udp, st)
	}
}

func TestValidatePortRanges(t *testing.T) {
	valid := map[string]string{
		"1024-65535":               "1024-65535",
		" 1024-1934 , 1936-65535 ": "1024-1934,1936-65535",
		"443":                      "443",
		"1-1,65535":                "1-1,65535",
	}
	for in, want := range valid {
		got, err := ValidatePortRanges(in)
		if err != nil || got != want {
			t.Errorf("%q: получено %q, %v; ожидалось %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "0", "012", "70000", "65536", "1024-", "-1024", "1024--1030", "2000-1000", "1024-1934,", "abc", "1024;1030"} {
		if _, err := ValidatePortRanges(in); err == nil {
			t.Errorf("%q должен отклоняться", in)
		}
	}
}

// TestGameFilterPorts: свои диапазоны портов сохраняются при смене режима,
// некорректное значение в файле заменяется стандартным — как в service.bat.
func TestGameFilterPorts(t *testing.T) {
	l := tempLayout(t)
	if err := os.WriteFile(filepath.Join(l.Bin, "winws2.exe"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// В сборке 1.x диапазонов нет.
	if err := (Layout{Utils: l.Utils}).SetGameFilterPorts("1024-2000", "1024-65535"); err == nil {
		t.Error("в 1.x должны отклоняться")
	}
	if err := l.SetGameFilterPorts(" 1024-1934,1936-65535 ", "1024-2000"); err != nil {
		t.Fatal(err)
	}
	if _, _, st := l.GameFilter(); st != "disabled" {
		t.Fatalf("режим без файла-флага должен остаться выключенным: %q", st)
	}
	if tcp, udp := l.GameFilterRanges(); tcp != "1024-1934,1936-65535" || udp != "1024-2000" {
		t.Fatalf("диапазоны: %s / %s", tcp, udp)
	}
	if err := l.SetGameFilter("tcp"); err != nil {
		t.Fatal(err)
	}
	tcp, udp, st := l.GameFilter()
	if tcp != "1024-1934,1936-65535" || udp != NoPorts || st != "enabled (TCP)" {
		t.Errorf("mode=tcp: %s / %s / %q", tcp, udp, st)
	}
	if err := l.SetGameFilter("all"); err != nil {
		t.Fatal(err)
	}
	tcp, udp, _ = l.GameFilter()
	if tcp != "1024-1934,1936-65535" || udp != "1024-2000" {
		t.Errorf("диапазоны потерялись при смене режима: %s / %s", tcp, udp)
	}
	if err := l.SetGameFilterPorts("70000", "1024-2000"); err == nil {
		t.Error("некорректный диапазон должен отклоняться")
	}
	// Некорректное значение в файле не ломает фильтр: берётся стандартное.
	flagFile := filepath.Join(l.Utils, "game_filter.enabled")
	if err := os.WriteFile(flagFile, []byte("mode=all\r\ntcp=99999\r\nudp=1024-3000\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if tcp, udp, st := l.GameFilter(); tcp != FullPortRange || udp != "1024-3000" || st != "enabled (TCP and UDP)" {
		t.Errorf("некорректные диапазоны в файле: %s / %s / %q", tcp, udp, st)
	}
}

func TestYouTubeWSMode(t *testing.T) {
	l := tempLayout(t)
	if err := os.WriteFile(filepath.Join(l.Bin, "winws2.exe"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if m := l.YouTubeWSMode(); m != "ws-disorder" {
		t.Errorf("без файла: %q", m)
	}
	if err := l.SetYouTubeWS("WS-FAKE "); err != nil {
		t.Fatal(err)
	}
	if m := l.YouTubeWSMode(); m != "ws-fake" {
		t.Errorf("после записи: %q", m)
	}
	if raw, _ := os.ReadFile(filepath.Join(l.Utils, "youtube_ws.enabled")); string(raw) != "mode=ws-fake\r\n" {
		t.Errorf("файл: %q", raw)
	}
	for _, m := range YouTubeWSModes {
		if err := l.SetYouTubeWS(m); err != nil {
			t.Errorf("%s: %v", m, err)
		}
		if got := l.YouTubeWSMode(); got != m {
			t.Errorf("%s: читается %q", m, got)
		}
	}
	if err := l.SetYouTubeWS("bogus"); err == nil {
		t.Error("неизвестный режим должен отклоняться")
	}
	// Файл без строки mode= — как в service.bat, выключено.
	if err := os.WriteFile(filepath.Join(l.Utils, "youtube_ws.enabled"), []byte("\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if m := l.YouTubeWSMode(); m != "disabled" {
		t.Errorf("без mode=: %q", m)
	}
	if err := os.Remove(filepath.Join(l.Bin, "winws2.exe")); err != nil {
		t.Fatal(err)
	}
	if m := l.YouTubeWSMode(); m != "" {
		t.Errorf("в 1.x режима нет: %q", m)
	}
	if err := l.SetYouTubeWS("ws-fake"); err == nil {
		t.Error("в 1.x должен отклоняться")
	}
}

func TestV2Format(t *testing.T) {
	l := tempLayout(t)
	if l.IsV2() || l.WinwsPath() != filepath.Join(l.Bin, "winws.exe") {
		t.Fatal("без winws2.exe должна быть ветка v1")
	}
	if err := os.WriteFile(filepath.Join(l.Bin, "winws2.exe"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !l.IsV2() || l.WinwsPath() != filepath.Join(l.Bin, "winws2.exe") {
		t.Fatal("с winws2.exe должна быть ветка v2")
	}
	if err := l.SetGameFilter("all"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(l.Utils, "game_filter.enabled"))
	if string(raw) != "mode=all\r\ntcp=1024-65535\r\nudp=1024-65535\r\n" {
		t.Errorf("файл Game Filter v2: %q", raw)
	}
	if tcp, udp, st := l.GameFilter(); tcp != FullPortRange || udp != FullPortRange || st == "disabled" {
		t.Errorf("GameFilter v2: %s %s %q", tcp, udp, st)
	}
	if err := os.WriteFile(filepath.Join(l.Utils, "game_filter.enabled"), []byte("mode=tcp\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if tcp, udp, _ := l.GameFilter(); tcp != FullPortRange || udp != NoPorts {
		t.Errorf("GameFilter mode=tcp: %s %s", tcp, udp)
	}
	// Старый файл после обновления мигрирует в mode=...
	if err := os.WriteFile(filepath.Join(l.Utils, "game_filter.enabled"), []byte("udp\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := l.MigrateGameFilter(); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(filepath.Join(l.Utils, "game_filter.enabled"))
	if string(raw) != "mode=udp\r\n" {
		t.Errorf("миграция: %q", raw)
	}
	// YouTube WS: без файла — ws-disorder.
	if opt, prof := l.YouTubeWS(); opt == "" || prof == "" {
		t.Error("без файла youtube_ws.enabled должен быть ws-disorder")
	}
	if err := os.WriteFile(filepath.Join(l.Utils, "youtube_ws.enabled"), []byte("mode=ws-fake\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if opt, prof := l.YouTubeWS(); !strings.Contains(opt, "wssize-compensate") || !strings.Contains(opt, "--blob=gz:0x00000000") || !strings.Contains(prof, "--lua-desync=fake:blob=gz") {
		t.Errorf("YouTubeWS ws-fake: %q / %q", opt, prof)
	}
	if opt, _ := l.YouTubeWS(); !strings.Contains(opt, filepath.Join(l.Root, "lua", "wssize-compensate.lua")) {
		t.Errorf("пути Lua в YoutubeWSOptions должны быть абсолютными: %q", opt)
	}
	if err := os.WriteFile(filepath.Join(l.Utils, "youtube_ws.enabled"), []byte("mode=disabled\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if opt, prof := l.YouTubeWS(); opt != "" || prof != "" {
		t.Error("youtube_ws disabled должен давать пустые переменные")
	}
}
