// Package listmerge вливает новые версии списков в локальные файлы, не теряя
// добавленное пользователем.
package listmerge

import (
	"fmt"
	"strings"
)

// Result — итог слияния одного списка.
type Result struct {
	// Data — новое содержимое файла; заполнено только при Changed.
	Data []byte
	// Added — записи, пришедшие из новой версии upstream (их в файле не было).
	Added int
	// Removed — записи, удалённые upstream (были в прежней его версии).
	Removed int
	// Kept — записи файла, добавленные не из upstream (пользовательские).
	Kept int
	// Changed — новый файл отличается от прежнего.
	Changed bool
}

// Summary описывает итог одной строкой — для журнала и интерфейса.
func (r Result) Summary() string {
	if !r.Changed {
		return fmt.Sprintf("без изменений (пользовательских записей: %d)", r.Kept)
	}
	return fmt.Sprintf("новых: %d, удалено upstream: %d, пользовательских сохранено: %d", r.Added, r.Removed, r.Kept)
}

// Merge вливает новую версию списка upstream в локальный файл local, зная
// прежнюю версию upstream — base:
//   - записи local, которых нет в base, добавлены не из upstream — они
//     сохраняются (Kept);
//   - записи, которые были в base и исчезли из upstream, удаляются (Removed);
//   - новые записи upstream дописываются в конце (Added);
//   - без base (первое обновление) получается объединение.
//
// Запись — непустая строка без пробелов по краям; пустые строки и порядок
// local сохраняются, переводы строк — как в local. Записи из elsewhere уже
// есть в файле вне этого списка (например, в hosts вне блока zapretctl) и
// повторно не добавляются.
func Merge(local, base, upstream, elsewhere []byte) Result {
	baseSet := entrySet(base)
	upSet := entrySet(upstream)
	seen := entrySet(elsewhere)
	localText := splitLines(local)
	localLines, eol := localText.lines, localText.eol

	var out []string
	var res Result
	for _, line := range localLines {
		e := strings.TrimSpace(line)
		switch {
		case e == "":
			out = append(out, line)
		case !upSet[e] && baseSet[e]:
			res.Removed++
		case !baseSet[e]:
			res.Kept++
			out = append(out, line)
		default:
			out = append(out, line)
		}
		if e != "" {
			seen[e] = true
		}
	}
	for _, e := range splitLines(upstream).lines {
		e = strings.TrimSpace(e)
		if e == "" || seen[e] {
			continue
		}
		seen[e] = true
		out = append(out, e)
		res.Added++
	}

	res.Changed = res.Added > 0 || res.Removed > 0
	if res.Changed {
		var b strings.Builder
		for _, line := range out {
			b.WriteString(line)
			b.WriteString(eol)
		}
		res.Data = []byte(b.String())
	}
	return res
}

// entrySet возвращает множество записей списка.
func entrySet(data []byte) map[string]bool {
	set := map[string]bool{}
	for _, line := range splitLines(data).lines {
		if e := strings.TrimSpace(line); e != "" {
			set[e] = true
		}
	}
	return set
}

type text struct {
	lines []string
	eol   string
}

// splitLines делит файл на строки без завершающего перевода и возвращает
// перевод строк первой строки (CRLF или LF).
func splitLines(data []byte) text {
	s := string(data)
	eol := "\n"
	if i := strings.IndexByte(s, '\n'); i > 0 && s[i-1] == '\r' {
		eol = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return text{lines: lines, eol: eol}
}
