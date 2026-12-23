package winws

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

// ServiceHostCommand — служебная команда zapretctl: процесс службы Windows
// «zapret». Служба запускается не движком напрямую, а этой командой: процесс
// держит псевдоконсоль движка (вывод — в лог utils\logs\winws-svc-<время>.log)
// и отвечает диспетчеру служб, поэтому остановка службы завершает движок.
const ServiceHostCommand = "svchost"

// ServiceHost выполняет роль службы serviceName: запускает движок и
// обслуживает команды диспетчера служб, пока движок работает или службу не
// остановили. Запускаться должен только диспетчером служб.
func ServiceHost(serviceName, logDir, engine string, args []string) error {
	return svc.Run(serviceName, &serviceHandler{logDir: logDir, engine: engine, args: args})
}

type serviceHandler struct {
	logDir, engine string
	args           []string
	pid            uint32 // PID запущенного движка
}

// Execute реализует svc.Handler: показывает диспетчеру служб состояние службы.
func (h *serviceHandler) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	const accepted = svc.AcceptStop | svc.AcceptShutdown
	status <- svc.Status{State: svc.StartPending}
	engine, err := h.startEngine()
	if err != nil {
		status <- svc.Status{State: svc.Stopped}
		return true, 1
	}
	h.pid = engine.pid()
	status <- svc.Status{State: svc.Running, Accepts: accepted}
	for {
		select {
		case <-engine.done():
			// Движок завершился сам: служба останавливается с кодом ошибки.
			engine.wait()
			status <- svc.Status{State: svc.Stopped}
			return true, 1
		case req := <-requests:
			switch req.Cmd {
			case svc.Interrogate:
				status <- req.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				engine.stop()
				status <- svc.Status{State: svc.Stopped}
				return false, 0
			}
		}
	}
}

// startEngine запускает движок с логом в псевдоконсоли; если псевдоконсоль
// недоступна — напрямую, чтобы служба всё равно работала.
func (h *serviceHandler) startEngine() (hostedEngine, error) {
	_ = os.MkdirAll(h.logDir, 0o755)
	pruneLogs(h.logDir, 30)
	logPath := filepath.Join(h.logDir, "winws-svc-"+time.Now().Format("20060102-150405")+".log")
	engine, err := startConsoleEngine(logPath, h.engine, h.args)
	if err == nil {
		return engine, nil
	}
	plain, plainErr := startPlainEngine(logPath, h.engine, h.args)
	if plainErr != nil {
		return nil, fmt.Errorf("псевдоконсоль: %v; прямой запуск: %v", err, plainErr)
	}
	fmt.Fprintf(plain.log, "псевдоконсоль недоступна, движок запущен напрямую: %v\n", err)
	return plain, nil
}

// plainEngine — движок, запущенный напрямую, без псевдоконсоли. Запасной
// вариант: вывод движка при этом буферуется и лог почти пуст.
type plainEngine struct {
	cmd      *exec.Cmd
	log      *os.File
	finished chan struct{}
}

func startPlainEngine(logPath, exe string, args []string) (*plainEngine, error) {
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return nil, err
	}
	e := &plainEngine{cmd: cmd, log: logFile, finished: make(chan struct{})}
	go func() {
		defer close(e.finished)
		_ = cmd.Wait()
		_ = logFile.Close()
	}()
	return e, nil
}

func (e *plainEngine) pid() uint32           { return uint32(e.cmd.Process.Pid) }
func (e *plainEngine) done() <-chan struct{} { return e.finished }
func (e *plainEngine) wait()                 { <-e.finished }
func (e *plainEngine) stop() {
	_ = e.cmd.Process.Kill()
	<-e.finished
}
