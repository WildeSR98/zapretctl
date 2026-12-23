package winws

import (
	"errors"
	"fmt"
	"runtime"
	"strings"

	"github.com/yusufpapurcu/wmi"

	"zapretctl/internal/strategy"
	"zapretctl/internal/zapret"
)

// Snapshot — сохранённые сведения о запущенном winws.exe: как в
// Get-WinwsSnapshot из test zapret.ps1 (Win32_Process).
type Snapshot struct {
	ProcessID      uint32
	ExecutablePath string
	CommandLine    string
	// Strategy — имя стратегии, если движок запустил zapretctl (иначе пусто).
	Strategy string
}

type win32Process struct {
	ProcessID       uint32
	ParentProcessId uint32
	ExecutablePath  string
	CommandLine     string
}

// win32Parent — родитель движка: имя стратегии достаётся из его командной строки.
type win32Parent struct {
	ProcessID   uint32
	CommandLine string
}

// queryWMI выполняет WMI-запрос в отдельной горутине на закреплённом потоке.
// Пакет wmi инициализирует COM в режиме MTA, а главный поток процесса уже
// инициализирован в режиме STA (init в pkg/edge библиотеки WebView2), поэтому
// запрос из главной горутины падает с RPC_E_CHANGED_MODE.
func queryWMI(query string, dst any) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		done <- wmi.Query(query, dst)
	}()
	return <-done
}

// TakeSnapshot возвращает список запущенных сейчас winws.exe. Ошибка WMI
// означает, что восстановить процессы после тестов не получится.
func TakeSnapshot() ([]Snapshot, error) {
	var procs []win32Process
	query := `SELECT ProcessId, ParentProcessId, ExecutablePath, CommandLine FROM Win32_Process WHERE Name = 'winws.exe' OR Name = 'winws2.exe'`
	if err := queryWMI(query, &procs); err != nil {
		return nil, fmt.Errorf("WMI-запрос Win32_Process: %w", err)
	}
	parents := make([]uint32, 0, len(procs))
	for _, p := range procs {
		if p.ParentProcessId != 0 {
			parents = append(parents, p.ParentProcessId)
		}
	}
	strategies := parentStrategies(parents)
	out := make([]Snapshot, 0, len(procs))
	for _, p := range procs {
		out = append(out, Snapshot{
			ProcessID:      p.ProcessID,
			ExecutablePath: p.ExecutablePath,
			CommandLine:    p.CommandLine,
			Strategy:       strategies[p.ParentProcessId],
		})
	}
	return out, nil
}

// parentStrategies возвращает по PID родителя имя стратегии, с которой
// родитель запустил движок. Родителем движка, запущенного zapretctl, служит
// процесс лога (LogHostCommand) с именем стратегии в командной строке.
func parentStrategies(parentIDs []uint32) map[uint32]string {
	if len(parentIDs) == 0 {
		return nil
	}
	conds := make([]string, 0, len(parentIDs))
	for _, id := range parentIDs {
		conds = append(conds, fmt.Sprintf("ProcessId=%d", id))
	}
	var parents []win32Parent
	query := `SELECT ProcessId, CommandLine FROM Win32_Process WHERE ` + strings.Join(conds, " OR ")
	if err := queryWMI(query, &parents); err != nil {
		return nil
	}
	out := make(map[uint32]string, len(parents))
	for _, p := range parents {
		if name, ok := strategyOfHost(p.CommandLine); ok {
			out[p.ProcessID] = name
		}
	}
	return out
}

// strategyOfHost достаёт имя стратегии из командной строки служебного
// процесса лога: zapretctl loghost <стратегия> <лог> <движок> …
func strategyOfHost(commandLine string) (string, bool) {
	parts := splitCommandLine(commandLine)
	if len(parts) < 4 || parts[1] != LogHostCommand || parts[2] == "" {
		return "", false
	}
	return parts[2], true
}

// RestoreSnapshot перезапускает процессы, которые были до тестов или
// обновления. Уже запущенные с той же командной строкой пропускаются.
// Движок, запущенный zapretctl из стратегии, стартует заново по её текущим
// аргументам и с логом — так после обновления он работает на новом движке.
// Прочий движок перезапускается с прежней командной строкой.
func RestoreSnapshot(layout zapret.Layout, snaps []Snapshot) error {
	current, err := TakeSnapshot()
	if err != nil {
		return err
	}
	active := make(map[string]bool, len(current))
	for _, c := range current {
		active[c.CommandLine] = true
	}
	var errs []error
	for _, s := range snaps {
		if s.ExecutablePath == "" || s.CommandLine == "" || active[s.CommandLine] {
			continue
		}
		exe, args := s.ExecutablePath, argsAfterExe(s.CommandLine, s.ExecutablePath)
		if cur, ok := strategyArgs(layout, s.Strategy); ok {
			exe, args = layout.WinwsPath(), cur
		}
		if _, err := startLogged(layout, s.Strategy, exe, args); err != nil {
			errs = append(errs, fmt.Errorf("PID %d: %w", s.ProcessID, err))
			continue
		}
		active[s.CommandLine] = true
	}
	return errors.Join(errs...)
}

// strategyArgs возвращает текущие аргументы стратегии name; ok=false, если
// имя не задано или такой стратегии больше нет — тогда движок перезапускается
// с прежней командной строкой.
func strategyArgs(layout zapret.Layout, name string) ([]string, bool) {
	if name == "" {
		return nil, false
	}
	list, _, err := strategy.LoadDir(layout.Root)
	if err != nil {
		return nil, false
	}
	s, ok := strategy.Find(list, name)
	if !ok {
		return nil, false
	}
	return s.Expand(layout.StrategyVars()), true
}

// argsAfterExe отрезает от командной строки путь к exe (в кавычках или без)
// и разбирает остаток на аргументы.
func argsAfterExe(commandLine, exePath string) []string {
	line := strings.TrimLeft(commandLine, " \t")
	var rest string
	switch {
	case strings.HasPrefix(line, `"`):
		if end := strings.Index(line[1:], `"`); end >= 0 {
			rest = line[1+end+1:]
		}
	case len(line) >= len(exePath) && strings.EqualFold(line[:len(exePath)], exePath):
		rest = line[len(exePath):]
	default:
		// exe в кавычках не найден — считаем первым токеном до пробела.
		if i := strings.IndexAny(line, " \t"); i >= 0 {
			rest = line[i:]
		}
	}
	return splitCommandLine(rest)
}

// splitCommandLine разбирает аргументы по правилам Windows: кавычки
// группируют пробелы и убираются, в том числе в середине аргумента.
func splitCommandLine(s string) []string {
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
