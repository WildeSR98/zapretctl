// Package strategy загружает стратегии обхода из существующих general*.bat.
// Это позволяет переиспользовать стратегии из релизов Flowseal без ручного
// копирования десятков флагов winws.exe: .bat-файл остаётся источником правды,
// пока стратегии не переехали в собственный JSON/TOML.
package strategy

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Vars — значения переменных, которые в .bat-файлах выглядят как %BIN%,
// %LISTS%, %GameFilterTCP%, %GameFilterUDP%. Пути должны оканчиваться на "\".
type Vars struct {
	Bin              string
	Lists            string
	Lua              string
	GameTCP          string
	GameUDP          string
	YoutubeWSOptions string
	YoutubeWSProfile string
}

// Strategy — одна стратегия zapret: имя и шаблон аргументов winws.exe.
type Strategy struct {
	Name   string
	Source string
	// Args — аргументы с плейсхолдерами {BIN}, {LISTS}, {GAME_TCP}, {GAME_UDP}.
	Args []string
}

var placeholder = strings.NewReplacer(
	"%BIN%", "{BIN}",
	"%LISTS%", "{LISTS}",
	"%LUA%", "{LUA}",
	"%GameFilterTCP%", "{GAME_TCP}",
	"%GameFilterUDP%", "{GAME_UDP}",
	"%YoutubeWSOptions%", "{YOUTUBE_WS_OPTIONS}",
	"%YoutubeWSProfile%", "{YOUTUBE_WS_PROFILE}",
)

// Expand подставляет пути и диапазоны портов. Исходная стратегия не меняется.
func (s Strategy) Expand(v Vars) []string {
	r := strings.NewReplacer(
		"{BIN}", v.Bin,
		"{LISTS}", v.Lists,
		"{LUA}", v.Lua,
		"{GAME_TCP}", v.GameTCP,
		"{GAME_UDP}", v.GameUDP,
	)
	out := make([]string, 0, len(s.Args)+8)
	for _, a := range s.Args {
		switch a {
		case "{YOUTUBE_WS_OPTIONS}":
			out = append(out, splitArgs(v.YoutubeWSOptions)...)
		case "{YOUTUBE_WS_PROFILE}":
			out = append(out, splitArgs(v.YoutubeWSProfile)...)
		default:
			out = append(out, r.Replace(a))
		}
	}
	return out
}

// ErrNoEngine — в файле нет запуска winws: это не стратегия.
var ErrNoEngine = errors.New("не найдена строка запуска winws.exe")

// LoadDir загружает все *.bat из dir, кроме service*.bat, — тот же набор,
// который предлагает установщик из service.bat. Файл, который не запускает
// winws, — не стратегия: он пропускается и возвращается вторым значением.
func LoadDir(dir string) (list []Strategy, skipped []string, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	var out []Strategy
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		low := strings.ToLower(name)
		if !strings.HasSuffix(low, ".bat") || strings.HasPrefix(low, "service") {
			continue
		}
		s, err := ParseBatFile(filepath.Join(dir, name))
		if err != nil {
			if errors.Is(err, ErrNoEngine) {
				skipped = append(skipped, name)
				continue
			}
			return nil, nil, err
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	if len(out) == 0 {
		if len(skipped) > 0 {
			return nil, nil, fmt.Errorf("в %s нет ни одного *.bat со стратегиями (пропущены без запуска winws: %s)", dir, strings.Join(skipped, ", "))
		}
		return nil, nil, fmt.Errorf("в %s нет ни одного *.bat со стратегиями", dir)
	}
	return out, skipped, nil
}

// Find ищет стратегию по имени без учёта регистра; ".bat" в конце можно не писать.
func Find(list []Strategy, name string) (Strategy, bool) {
	want := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), ".bat"))
	for _, s := range list {
		if strings.ToLower(s.Name) == want {
			return s, true
		}
	}
	return Strategy{}, false
}

// ParseBatFile вырезает из general*.bat командную строку winws.exe.
func ParseBatFile(path string) (Strategy, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Strategy{}, err
	}
	text := strings.TrimPrefix(string(raw), "\ufeff")
	text = strings.ReplaceAll(text, "\r\n", "\n")

	// Склеиваем продолжения строк: в cmd.exe строка, оканчивающаяся на ^,
	// продолжается на следующей. Каретку и перевод строки заменяем пробелом.
	var logical []string
	var cur strings.Builder
	continued := false // предыдущая строка закончилась знаком ^
	for _, line := range strings.Split(text, "\n") {
		right := strings.TrimRight(line, " \t\r")
		if strings.HasSuffix(right, "^") {
			cur.WriteString(strings.TrimSuffix(right, "^"))
			cur.WriteByte(' ')
			continued = true
			continue
		}
		if continued && right == "" {
			// Пустая строка внутри продолжения (как в general*.bat 2.x):
			// cmd.exe продолжает команду на следующей строке.
			continue
		}
		continued = false
		cur.WriteString(line)
		logical = append(logical, cur.String())
		cur.Reset()
	}
	if cur.Len() > 0 {
		logical = append(logical, cur.String())
	}

	for _, line := range logical {
		low := strings.ToLower(line)
		idx := strings.Index(low, "winws2.exe")
		engineLen := len("winws2.exe")
		if idx < 0 {
			idx = strings.Index(low, "winws.exe")
			engineLen = len("winws.exe")
		}
		if idx < 0 {
			continue
		}
		rest := strings.TrimLeft(line[idx+engineLen:], " \t")
		rest = strings.TrimPrefix(rest, `"`)
		args := splitArgs(rest)
		if len(args) == 0 {
			return Strategy{}, fmt.Errorf("%s: у winws.exe нет аргументов", filepath.Base(path))
		}
		for i := range args {
			args[i] = placeholder.Replace(args[i])
		}
		base := filepath.Base(path)
		return Strategy{
			Name:   strings.TrimSuffix(base, filepath.Ext(base)),
			Source: path,
			Args:   args,
		}, nil
	}
	return Strategy{}, fmt.Errorf("%s: %w", filepath.Base(path), ErrNoEngine)
}

// splitArgs разбирает аргументы по правилам Windows: кавычки могут стоять
// в середине аргумента (--hostlist="C:\path\list.txt") и убираются.
func splitArgs(s string) []string {
	var args []string
	var b strings.Builder
	inQuote, started := false, false
	flush := func() {
		if started || b.Len() > 0 {
			args = append(args, b.String())
			b.Reset()
			started = false
		}
	}
	for _, r := range s {
		switch {
		case r == '"':
			inQuote = !inQuote
			started = true
		case (r == ' ' || r == '\t') && !inQuote:
			flush()
		default:
			b.WriteRune(r)
			started = true
		}
	}
	flush()
	return args
}
