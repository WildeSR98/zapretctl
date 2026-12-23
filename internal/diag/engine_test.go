package diag

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zapretctl/internal/zapret"
)

// TestEngineLogVerdict: логи — реальный вывод winws2.exe, снятый запусками с
// испорченными файлами, аргументами и правами.
func TestEngineLogVerdict(t *testing.T) {
	const started = "github version v1.0.7\n\nwe have 2 user defined desync profile(s)\n" +
		"Loading ipset /lists/ipset-all.txt\nwindivert initialized. capture is started.\nLUA v5.1 LuaJIT 2.1\n"
	cases := []struct{ name, log, status, detail string }{
		{"ok", started, "ok", "движок запустился, перехват работает"},
		{"dll", "error while loading shared libraries: WinDivert.dll: cannot open shared object file: No such file or directory",
			"fail", "в bin не хватает файлов движка (WinDivert.dll, cygwin1.dll) — распакуйте дистрибутив заново — в логе: error while loading shared libraries: WinDivert.dll: cannot open shared object file: No such file or directory"},
		{"denied", started + "windivert: error opening filter: Access is denied.",
			"fail", "движку отказано в доступе — запустите zapretctl от имени администратора — в логе: windivert: error opening filter: Access is denied."},
		{"driver", "windivert: error opening filter: The system cannot find the file specified.",
			"fail", "WinDivert не открылся — проверьте, что в bin лежат WinDivert64.sys и WinDivert.dll одной версии и антивирус не удалил драйвер — в логе: windivert: error opening filter: The system cannot find the file specified."},
		{"option", "winws2: unknown option -- dpi-desync=fake\n @<config_file>|$<config_file>",
			"fail", "движок не понимает аргументы стратегии — general*.bat и движок от разных версий, обновите дистрибутив целиком — в логе: winws2: unknown option -- dpi-desync=fake"},
		{"value", "bad value for --wf-tcp-out", "fail",
			"неверное значение параметра стратегии — проверьте general*.bat и диапазоны портов Game Filter — в логе: bad value for --wf-tcp-out"},
		{"hostlist", "cannot access hostlist file 'C:\\nope.txt'\nfailed to register hostlist 'C:\\nope.txt'",
			"fail", "нет файла списка доменов — обновите списки — в логе: cannot access hostlist file 'C:\\nope.txt'"},
		{"ipset", "cannot access ipset file 'C:\\nope.txt'",
			"fail", "нет файла списка IP-адресов — обновите списки — в логе: cannot access ipset file 'C:\\nope.txt'"},
		{"lua-file", "bad file '..\\lua\\zapret-lib.lua'",
			"fail", "движок не нашёл файл — обычно это lua-скрипт; папка lua неполная, обновите дистрибутив — в логе: bad file '..\\lua\\zapret-lib.lua'"},
		{"lua-func", started + "desync function 'fake' does not exist",
			"fail", "в lua-скриптах нет функции, которую просит стратегия — lua и general*.bat от разных версий, обновите дистрибутив — в логе: desync function 'fake' does not exist"},
		{"empty", " \n", "warn", "лог пуст — движок не успел ничего вывести"},
		{"unknown", "something odd\nlast line\n", "warn", "движок не дошёл до перехвата — последняя строка лога: last line"},
	}
	for _, c := range cases {
		if status, detail := engineLogVerdict(c.log); status != c.status || detail != c.detail {
			t.Errorf("%s: (%s, %q), ожидалось (%s, %q)", c.name, status, detail, c.status, c.detail)
		}
	}
}

// TestEngineLogChecks: без логов — предупреждение; имя файла дописывается к
// результату; кириллица в ошибке даёт отдельную проверку.
func TestEngineLogChecks(t *testing.T) {
	l := zapret.Layout{Utils: filepath.Join(t.TempDir(), "utils")}
	checks := EngineLogChecks(l)
	if len(checks) != 1 || checks[0].Status != "warn" || !strings.Contains(checks[0].Detail, "нет логов") {
		t.Errorf("без логов: %+v", checks)
	}

	logs := filepath.Join(l.Utils, "logs")
	os.MkdirAll(logs, 0o755)
	os.WriteFile(filepath.Join(logs, "winws-20261223-171234.log"), []byte("windivert initialized. capture is started.\n"), 0o644)
	os.WriteFile(filepath.Join(logs, "winws-20260101-000000.log"), []byte("cannot access hostlist file 'C:\\Загрузки\\nope.txt'\n"), 0o644)
	checks = EngineLogChecks(l)
	if len(checks) != 2 || checks[0].Status != "fail" ||
		checks[0].Detail != "нет файла списка доменов — обновите списки — в логе: cannot access hostlist file 'C:\\Загрузки\\nope.txt' · лог: winws-20260101-000000.log" ||
		checks[1].ID != "engine-log-path" || checks[1].Status != "warn" {
		t.Errorf("с ошибкой и кириллицей: %+v", checks)
	}
}
