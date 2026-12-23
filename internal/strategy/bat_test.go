package strategy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSplitArgs(t *testing.T) {
	got := splitArgs(`--wf-tcp=80,443 --hostlist="C:\my dir\list.txt" --new --dpi-desync=fake --flag="a b"`)
	want := []string{
		"--wf-tcp=80,443",
		`--hostlist=C:\my dir\list.txt`,
		"--new",
		"--dpi-desync=fake",
		`--flag=a b`,
	}
	if len(got) != len(want) {
		t.Fatalf("получено %d аргументов, ожидалось %d: %q", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("аргумент %d: получено %q, ожидалось %q", i, got[i], want[i])
		}
	}
}

func TestParseBatText(t *testing.T) {
	const bat = "@echo off\r\n" +
		"set \"BIN=%~dp0bin\\\"\r\n" +
		"set \"LISTS=%~dp0lists\\\"\r\n" +
		"start \"zapret: %~n0\" /min \"%BIN%winws.exe\" --wf-tcp=80,443,%GameFilterTCP% ^\r\n" +
		"--wf-udp=443,%GameFilterUDP% --new ^\r\n" +
		"--hostlist=\"%LISTS%list-general.txt\" --ipset=\"%LISTS%ipset-all.txt\"\r\n"

	dir := t.TempDir()
	path := filepath.Join(dir, "general (TEST).bat")
	if err := os.WriteFile(path, []byte(bat), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := ParseBatFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "general (TEST)" {
		t.Errorf("имя: %q", s.Name)
	}
	if len(s.Args) != 5 {
		t.Fatalf("ожидалось 5 аргументов, получено %d: %q", len(s.Args), s.Args)
	}
	if s.Args[0] != "--wf-tcp=80,443,{GAME_TCP}" {
		t.Errorf("аргумент 0: %q", s.Args[0])
	}
	if s.Args[2] != "--new" || s.Args[3] != `--hostlist={LISTS}list-general.txt` {
		t.Errorf("аргументы 2–3: %q, %q", s.Args[2], s.Args[3])
	}

	v := Vars{Bin: `C:\z\bin\`, Lists: `C:\z\lists\`, GameTCP: "1024-65535", GameUDP: "12"}
	got := s.Expand(v)
	if got[0] != "--wf-tcp=80,443,1024-65535" || got[1] != "--wf-udp=443,12" {
		t.Errorf("Expand: %q", got)
	}
	if got[3] != `--hostlist=C:\z\lists\list-general.txt` {
		t.Errorf("Expand: %q", got[3])
	}
}

// TestShippedStrategies проверяет реальные general*.bat рядом с проектом.
// Если zapretctl скопирован отдельно от них, тест пропускается.
func TestShippedStrategies(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	list, _, err := LoadDir(root)
	if err != nil {
		t.Skipf("general*.bat не найдены рядом с проектом: %v", err)
	}
	v := Vars{Bin: `C:\z\bin\`, Lists: `C:\z\lists\`, GameTCP: "1024-65535", GameUDP: "1024-65535"}
	for _, s := range list {
		if len(s.Args) == 0 {
			t.Errorf("%s: нет аргументов", s.Name)
			continue
		}
		// 1.x начинает с --wf-tcp=, 2.x — с --wf-tcp-out=.
		if !strings.HasPrefix(s.Args[0], "--wf-tcp") {
			t.Errorf("%s: первый аргумент %q", s.Name, s.Args[0])
		}
		for i, a := range s.Expand(v) {
			if strings.ContainsAny(a, "%{}") {
				t.Errorf("%s: аргумент %d не развёрнут: %q", s.Name, i, a)
			}
		}
	}
	t.Logf("разобрано стратегий: %d", len(list))
}

// TestLoadDirSkipsForeignBat: чужой *.bat в корне не должен ломать загрузку
// стратегий.
func TestLoadDirSkipsForeignBat(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"general.bat":   "@echo off\r\nstart \"x\" /min \"%BIN%winws.exe\" --wf-tcp=80,443 --new\r\n",
		"my-helper.bat": "@echo off\r\necho hello\r\n",
		"service.bat":   "echo not a strategy\r\n",
		"service-x.bat": "echo not a strategy\r\n",
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	list, skipped, err := LoadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "general" {
		t.Fatalf("стратегии: %+v", list)
	}
	if len(skipped) != 1 || skipped[0] != "my-helper.bat" {
		t.Errorf("пропущенные: %q", skipped)
	}

	// Файл, который запускает winws без аргументов, — сломанная стратегия:
	// это ошибка, а не пропуск.
	os.Remove(filepath.Join(dir, "general.bat"))
	os.Remove(filepath.Join(dir, "my-helper.bat"))
	broken := "@echo off\r\nstart \"x\" /min \"%BIN%winws.exe\"\r\n"
	if err := os.WriteFile(filepath.Join(dir, "broken.bat"), []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadDir(dir); err == nil {
		t.Fatal("ожидалась ошибка для broken.bat")
	}
}

func TestExpandV2Placeholders(t *testing.T) {
	s := Strategy{Args: []string{
		"--wf-tcp-out=80",
		"{YOUTUBE_WS_OPTIONS}",
		"--lua-init=@{LUA}blobs.lua",
		"{YOUTUBE_WS_PROFILE}",
	}}
	got := s.Expand(Vars{
		Lua:              `C:\z\lua\`,
		YoutubeWSOptions: `--wf-tcp-empty=1 --lua-init=@"..\lua\wssize-compensate.lua" --lua-init=@"..\lua\wssize-retry.lua" --blob=gz:0x00000000`,
		YoutubeWSProfile: `--name=GooglevideoWS --filter-tcp=443 --hostlist-domains=googlevideo.com --new`,
	})
	want := []string{
		"--wf-tcp-out=80",
		"--wf-tcp-empty=1",
		"--lua-init=@..\\lua\\wssize-compensate.lua",
		"--lua-init=@..\\lua\\wssize-retry.lua",
		"--blob=gz:0x00000000",
		`--lua-init=@C:\z\lua\blobs.lua`,
		"--name=GooglevideoWS",
		"--filter-tcp=443",
		"--hostlist-domains=googlevideo.com",
		"--new",
	}
	if len(got) != len(want) {
		t.Fatalf("аргументов %d, ожидалось %d: %q", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("аргумент %d: %q, ожидалось %q", i, got[i], want[i])
		}
	}
}

func TestParseBatV2Engine(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "general.bat")
	bat := "start \"x\" /min \"%BIN%winws2.exe\" --wf-tcp-out=80 %YoutubeWSOptions% --lua-init=@\"%LUA%blobs.lua\" ^\r\n--new\r\n"
	if err := os.WriteFile(p, []byte(bat), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := ParseBatFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Args) != 4 || s.Args[1] != "{YOUTUBE_WS_OPTIONS}" || s.Args[2] != "--lua-init=@{LUA}blobs.lua" || s.Args[3] != "--new" {
		t.Errorf("аргументы: %q", s.Args)
	}
}

// TestParseBatBlankLinesInContinuation повторяет структуру general*.bat 2.x,
// где группы аргументов внутри ^-продолжения разделены пустыми строками.
func TestParseBatBlankLinesInContinuation(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "general (BLANK).bat")
	bat := "@echo off\r\n\r\nstart \"zapret: %~n0\" /min \"%BIN%winws2.exe\" --wf-tcp-out=80 ^\r\n\r\n" +
		"--lua-init=@\"%LUA%blobs.lua\" ^\r\n--lua-init=@\"%LUA%lib.lua\" ^\r\n\r\n" +
		"--new ^\r\n--name=\"A B\" ^\r\n\r\n--filter-udp=443\r\n"
	if err := os.WriteFile(p, []byte(bat), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := ParseBatFile(p)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--wf-tcp-out=80", `--lua-init=@{LUA}blobs.lua`, `--lua-init=@{LUA}lib.lua`, "--new", `--name=A B`, "--filter-udp=443"}
	if len(s.Args) != len(want) {
		t.Fatalf("аргументов %d, ожидалось %d: %q", len(s.Args), len(want), s.Args)
	}
	for i := range want {
		if s.Args[i] != want[i] {
			t.Errorf("аргумент %d: %q, ожидалось %q", i, s.Args[i], want[i])
		}
	}
}
