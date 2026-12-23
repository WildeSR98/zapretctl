package diag

import (
	"path/filepath"
	"strings"

	"zapretctl/internal/winws"
	"zapretctl/internal/zapret"
)

// engineHint — строка лога движка (в нижнем регистре) и что она значит;
// detail — объяснение с местом {0} под саму строку.
type engineHint struct {
	mark   string
	status string
	detail string
}

// engineHints — сообщения winws2, снятые запусками движка с испорченными
// файлами, аргументами и правами. Совпадение — первое по порядку, поэтому
// частные случаи (отказ в доступе) стоят раньше общих (любая ошибка WinDivert).
var engineHints = []engineHint{
	{"error while loading shared libraries", "fail",
		"в bin не хватает файлов движка (WinDivert.dll, cygwin1.dll) — распакуйте дистрибутив заново — в логе: {0}"},
	{"windivert: error opening filter: access is denied", "fail",
		"движку отказано в доступе — запустите zapretctl от имени администратора — в логе: {0}"},
	{"windivert: error opening filter:", "fail",
		"WinDivert не открылся — проверьте, что в bin лежат WinDivert64.sys и WinDivert.dll одной версии и антивирус не удалил драйвер — в логе: {0}"},
	{"unknown option --", "fail",
		"движок не понимает аргументы стратегии — general*.bat и движок от разных версий, обновите дистрибутив целиком — в логе: {0}"},
	{"bad value for --", "fail",
		"неверное значение параметра стратегии — проверьте general*.bat и диапазоны портов Game Filter — в логе: {0}"},
	{"cannot access hostlist file", "fail", "нет файла списка доменов — обновите списки — в логе: {0}"},
	{"failed to register hostlist", "fail", "нет файла списка доменов — обновите списки — в логе: {0}"},
	{"cannot access ipset file", "fail", "нет файла списка IP-адресов — обновите списки — в логе: {0}"},
	{"failed to register ipset", "fail", "нет файла списка IP-адресов — обновите списки — в логе: {0}"},
	{"bad file '", "fail",
		"движок не нашёл файл — обычно это lua-скрипт; папка lua неполная, обновите дистрибутив — в логе: {0}"},
	{"desync function '", "fail",
		"в lua-скриптах нет функции, которую просит стратегия — lua и general*.bat от разных версий, обновите дистрибутив — в логе: {0}"},
}

// EngineLogChecks читает последний лог движка и объясняет, почему zapret не
// работает: частые сообщения winws переведены в подсказки. Части результата
// разделены « · » — окно переводит их по одной.
func EngineLogChecks(layout zapret.Layout) []Check {
	c := Check{ID: "engine-log", Title: "Лог движка"}
	path, content, err := winws.LatestLog(layout)
	if err != nil {
		c.Status, c.Detail = "warn", "в utils\\logs нет логов — zapret через zapretctl ещё не запускался"
		return []Check{c}
	}
	c.Status, c.Detail = engineLogVerdict(content)
	c.Detail += " · лог: " + filepath.Base(path)
	if c.Status != "fail" || !hasCyrillic(content) {
		return []Check{c}
	}
	return []Check{c, Check{
		ID: "engine-log-path", Title: "Кириллица в пути", Status: "warn",
		Detail: "в ошибке движка есть кириллица — возможно, файл не открылся из-за такого пути; перенесите дистрибутив в папку без кириллицы",
	}}
}

// engineLogVerdict оценивает текст лога: известная ошибка winws с подсказкой,
// успешный старт перехвата или последняя строка непонятного лога.
func engineLogVerdict(content string) (status, detail string) {
	lines := strings.Split(content, "\n")
	for _, hint := range engineHints {
		for _, line := range lines {
			if strings.Contains(strings.ToLower(line), hint.mark) {
				return hint.status, strings.Replace(hint.detail, "{0}", strings.TrimSpace(line), 1)
			}
		}
	}
	for _, line := range lines {
		if strings.Contains(line, "windivert initialized") {
			return "ok", "движок запустился, перехват работает"
		}
	}
	if strings.TrimSpace(content) == "" {
		return "warn", "лог пуст — движок не успел ничего вывести"
	}
	last := ""
	for i := len(lines) - 1; i >= 0; i-- {
		if last = strings.TrimSpace(lines[i]); last != "" {
			break
		}
	}
	return "warn", strings.Replace("движок не дошёл до перехвата — последняя строка лога: {0}", "{0}", last, 1)
}
