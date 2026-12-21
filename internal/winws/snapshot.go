package winws

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/yusufpapurcu/wmi"
	"golang.org/x/sys/windows"
)

// Snapshot — сохранённые сведения о запущенном winws.exe: как в
// Get-WinwsSnapshot из test zapret.ps1 (Win32_Process).
type Snapshot struct {
	ProcessID      uint32
	ExecutablePath string
	CommandLine    string
}

type win32Process struct {
	ProcessID      uint32
	ExecutablePath string
	CommandLine    string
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
	query := `SELECT ProcessId, ExecutablePath, CommandLine FROM Win32_Process WHERE Name = 'winws.exe' OR Name = 'winws2.exe'`
	if err := queryWMI(query, &procs); err != nil {
		return nil, fmt.Errorf("WMI-запрос Win32_Process: %w", err)
	}
	out := make([]Snapshot, 0, len(procs))
	for _, p := range procs {
		out = append(out, Snapshot{
			ProcessID:      p.ProcessID,
			ExecutablePath: p.ExecutablePath,
			CommandLine:    p.CommandLine,
		})
	}
	return out, nil
}

// RestoreSnapshot перезапускает процессы, которые были до тестов. Уже
// запущенные с той же командной строкой пропускаются.
func RestoreSnapshot(snaps []Snapshot) error {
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
		args := argsAfterExe(s.CommandLine, s.ExecutablePath)
		cmd := exec.Command(s.ExecutablePath, args...)
		cmd.Dir = filepath.Dir(s.ExecutablePath)
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP,
		}
		if err := cmd.Start(); err != nil {
			errs = append(errs, fmt.Errorf("PID %d: %w", s.ProcessID, err))
			continue
		}
		_ = cmd.Process.Release()
		active[s.CommandLine] = true
	}
	return errors.Join(errs...)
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
