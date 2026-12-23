// Package winws запускает и останавливает процесс winws.exe.
package winws

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"zapretctl/internal/winproc"
	"zapretctl/internal/zapret"
)

// Start запускает стратегию strategyName движком этой сборки через скрытую
// псевдоконсоль и не ждёт его завершения. Процесс переживает выход zapretctl:
// его вывод в utils\logs\winws-<дата>-<время>.log пишет служебный процесс
// zapretctl (LogHostCommand), который живёт, пока работает движок. Возвращает
// PID движка. Имя стратегии попадает в командную строку служебного процесса —
// по нему RestoreSnapshot перезапускает движок с текущими аргументами стратегии.
func Start(layout zapret.Layout, strategyName string, args []string) (int, error) {
	return startLogged(layout, strategyName, layout.WinwsPath(), args)
}

// startLogged запускает exe с аргументами так же, как Start, но любым движком.
func startLogged(layout zapret.Layout, strategyName, exe string, args []string) (int, error) {
	if err := layout.EnsureUserLists(); err != nil {
		return 0, err
	}
	logDir := filepath.Join(layout.Utils, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return 0, fmt.Errorf("создание каталога логов: %w", err)
	}
	pruneLogs(logDir, 30)
	logPath := filepath.Join(logDir, "winws-"+time.Now().Format("20060102-150405")+".log")
	self, err := os.Executable()
	if err != nil {
		return 0, fmt.Errorf("путь к zapretctl: %w", err)
	}
	host := exec.Command(self, append([]string{LogHostCommand, strategyName, logPath, exe}, args...)...)
	host.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	pipe, err := host.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err := host.Start(); err != nil {
		return 0, fmt.Errorf("запуск winws.exe: %w", err)
	}
	defer pipe.Close()
	pid, err := readHostReply(pipe)
	if err != nil {
		_ = host.Process.Kill()
	}
	_ = host.Process.Release()
	return pid, err
}

// readHostReply ждёт первую строку служебного процесса: PID движка или
// ERR с причиной отказа.
func readHostReply(pipe io.Reader) (int, error) {
	lines := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(pipe).ReadString('\n')
		lines <- strings.TrimSpace(line)
	}()
	var line string
	select {
	case line = <-lines:
	case <-time.After(15 * time.Second):
		return 0, errors.New("запуск winws.exe: служебный процесс лога не ответил")
	}
	const pidPrefix = "PID "
	switch {
	case strings.HasPrefix(line, HostErrorPrefix):
		return 0, fmt.Errorf("запуск winws.exe: %s", strings.TrimPrefix(line, HostErrorPrefix))
	case strings.HasPrefix(line, pidPrefix):
		if pid, err := strconv.Atoi(strings.TrimPrefix(line, pidPrefix)); err == nil && pid > 0 {
			return pid, nil
		}
	}
	return 0, fmt.Errorf("запуск winws.exe: неожиданный ответ служебного процесса лога %q", line)
}

// pruneLogs оставляет в каталоге не более keep самых свежих логов winws.
func pruneLogs(dir string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type logFile struct {
		name string
		mod  time.Time
	}
	var logs []logFile
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "winws-") || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		logs = append(logs, logFile{name: e.Name(), mod: info.ModTime()})
	}
	if len(logs) <= keep {
		return
	}
	sort.Slice(logs, func(i, j int) bool { return logs[i].mod.After(logs[j].mod) })
	for _, lf := range logs[keep:] {
		_ = os.Remove(filepath.Join(dir, lf.name))
	}
}

// LatestLog возвращает путь и последние ~64 КБ самого свежего лога winws.
func LatestLog(layout zapret.Layout) (path, content string, err error) {
	dir := filepath.Join(layout.Utils, "logs")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", "", err
	}
	var newest string
	var newestTime time.Time
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		info, ierr := e.Info()
		if ierr != nil {
			continue
		}
		if newest == "" || info.ModTime().After(newestTime) {
			newest, newestTime = e.Name(), info.ModTime()
		}
	}
	if newest == "" {
		return "", "", os.ErrNotExist
	}
	path = filepath.Join(dir, newest)
	data, err := os.ReadFile(path)
	if err != nil {
		return path, "", err
	}
	if len(data) > 64<<10 {
		data = data[len(data)-64<<10:]
	}
	return path, string(data), nil
}

var processNames = []string{"winws.exe", "winws2.exe"}

// Running сообщает, есть ли в системе процесс winws.exe или winws2.exe.
func Running() bool {
	for _, name := range processNames {
		out, err := winproc.Hide(exec.Command("tasklist", "/FI", "IMAGENAME eq "+name, "/NH", "/FO", "CSV")).Output()
		if err != nil {
			continue
		}
		if bytes.Contains(bytes.ToLower(out), []byte(name)) {
			return true
		}
	}
	return false
}

// StopAll завершает все процессы winws.exe и winws2.exe.
// Отсутствие процессов ошибкой не считается.
func StopAll() error {
	out, err := winproc.Hide(exec.Command("taskkill", "/IM", "winws.exe", "/IM", "winws2.exe", "/F")).CombinedOutput()
	if err != nil && Running() {
		return fmt.Errorf("taskkill winws.exe: %w: %s", err, bytes.TrimSpace(out))
	}
	return nil
}
