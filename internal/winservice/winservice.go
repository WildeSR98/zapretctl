// Package winservice управляет службой Windows "zapret", зарегистрированной
// поверх winws.exe, — те же операции, что делает service.bat (Install/Remove).
package winservice

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"zapretctl/internal/winws"
	"zapretctl/internal/zapret"
)

const (
	Name        = "zapret"
	DisplayName = "zapret"
	Description = "Zapret DPI bypass software"
	DivertName  = "WinDivert"
)

// strategyValue — параметр в разделе службы, где хранится стратегия, из
// которой установлена служба. Тот же параметр пишет service.bat, поэтому
// service.bat и zapretctl понимают установки друг друга.
const strategyValue = "zapret-discord-youtube"

// IsElevated сообщает, запущены ли мы от имени администратора.
func IsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// Install (пере)создаёт службу zapret, ставит автозапуск и запускает её.
// Служба запускается через zapretctl (winws.ServiceHostCommand): её процесс
// держит псевдоконсоль движка и пишет вывод движка в utils\logs. Поэтому
// zapretctl.exe должен оставаться на месте, пока служба установлена. Нужны
// права администратора. Если службу не удалось запустить, она удаляется.
// strategyName запоминается в реестре (см. Strategy), чтобы автообновление
// могло переустановить службу.
func Install(layout zapret.Layout, strategyName string, args []string) error {
	if err := layout.EnsureUserLists(); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("путь к zapretctl: %w", err)
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("подключение к диспетчеру служб: %w", err)
	}
	defer m.Disconnect()

	if err := remove(m, Name, 20*time.Second); err != nil {
		return err
	}

	// mgr.CreateService сам экранирует и путь, и каждый аргумент
	// (syscall.EscapeArg), поэтому передаём их как есть.
	serviceArgs := append([]string{winws.ServiceHostCommand, filepath.Join(layout.Utils, "logs"), layout.WinwsPath()}, args...)
	s, err := m.CreateService(Name, self, mgr.Config{
		DisplayName: DisplayName,
		Description: Description,
		StartType:   mgr.StartAutomatic,
	}, serviceArgs...)
	if err != nil {
		return fmt.Errorf("создание службы %s: %w", Name, err)
	}
	defer s.Close()
	if err := setStrategy(strategyName); err != nil {
		_ = s.Delete()
		return fmt.Errorf("запись стратегии службы: %w", err)
	}
	if err := s.Start(); err != nil {
		_ = s.Delete()
		return fmt.Errorf("запуск службы %s: %w", Name, err)
	}
	if err := waitState(s, svc.Running, 15*time.Second); err != nil {
		_, _ = s.Control(svc.Stop)
		_ = s.Delete()
		return err
	}
	return nil
}

// Uninstall останавливает и удаляет службу zapret. Служебные объекты WinDivert
// не трогаем: драйвер выгружается сам, когда его не использует ни один процесс.
func Uninstall() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("подключение к диспетчеру служб: %w", err)
	}
	defer m.Disconnect()
	return remove(m, Name, 20*time.Second)
}

// Stop останавливает службу zapret, если она установлена и запущена.
// Нужны права администратора.
func Stop() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("подключение к диспетчеру служб: %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(Name)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return nil
		}
		return fmt.Errorf("открытие службы %s: %w", Name, err)
	}
	defer s.Close()
	st, err := s.Query()
	if err != nil {
		return err
	}
	if st.State == svc.Stopped {
		return nil
	}
	if _, err := s.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
		return fmt.Errorf("остановка службы %s: %w", Name, err)
	}
	return waitState(s, svc.Stopped, 20*time.Second)
}

// Start запускает уже установленную службу zapret с её текущими аргументами.
// Нужны права администратора.
func Start() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("подключение к диспетчеру служб: %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(Name)
	if err != nil {
		return fmt.Errorf("открытие службы %s: %w", Name, err)
	}
	defer s.Close()
	if err := s.Start(); err != nil {
		if st, qerr := s.Query(); qerr == nil && st.State == svc.Running {
			return nil
		}
		return fmt.Errorf("запуск службы %s: %w", Name, err)
	}
	return waitState(s, svc.Running, 20*time.Second)
}

// connect открывает диспетчер служб с правом подключения — этого хватает для
// запроса состояния и конфигурации службы и не требует администратора.
func connect() (*mgr.Mgr, error) {
	h, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return nil, err
	}
	return &mgr.Mgr{Handle: h}, nil
}

// openService открывает службу name с указанными правами (mgr.OpenService
// запрашивает SERVICE_ALL_ACCESS, что без администратора даёт отказ).
func openService(m *mgr.Mgr, name string, access uint32) (*mgr.Service, error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.OpenService(m.Handle, p, access)
	if err != nil {
		return nil, err
	}
	return &mgr.Service{Name: name, Handle: h}, nil
}

// serviceKey — раздел службы name в реестре.
func serviceKey(name string) string {
	return `SYSTEM\CurrentControlSet\Services\` + name
}

// setStrategy запоминает стратегию, из которой установлена служба.
func setStrategy(name string) error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, serviceKey(Name), registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(strategyValue, name)
}

// Strategy возвращает имя стратегии, из которой установлена служба, или ""
// (служба не установлена либо имя не записано). Работает без администратора.
func Strategy() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, serviceKey(Name), registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	name, _, err := k.GetStringValue(strategyValue)
	if err != nil {
		return ""
	}
	return name
}

// BinaryPath возвращает командную строку службы (ImagePath) или "".
// Читается из реестра: QueryServiceConfig для командной строки полной
// стратегии (~5 КБ) завершается ошибкой 1734. Работает без администратора.
func BinaryPath(name string) string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, serviceKey(name), registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	imagePath, _, err := k.GetStringValue("ImagePath")
	if err != nil {
		return ""
	}
	return imagePath
}

// Query возвращает состояние службы в том же виде, что и `sc query name`:
// RUNNING, STOPPED, START_PENDING и т.д. Читается через SCM API, поэтому не
// зависит от языка Windows и работает без прав администратора.
func Query(name string) (state string, installed bool, err error) {
	m, err := connect()
	if err != nil {
		return "", false, fmt.Errorf("подключение к диспетчеру служб: %w", err)
	}
	defer m.Disconnect()
	s, err := openService(m, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) || errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
			return "не установлена", false, nil
		}
		return "", false, fmt.Errorf("открытие службы %s: %w", name, err)
	}
	defer s.Close()
	st, err := s.Query()
	if err != nil {
		return "", false, fmt.Errorf("состояние службы %s: %w", name, err)
	}
	return stateName(st.State), true, nil
}

func stateName(state svc.State) string {
	switch state {
	case svc.Stopped:
		return "STOPPED"
	case svc.StartPending:
		return "START_PENDING"
	case svc.StopPending:
		return "STOP_PENDING"
	case svc.Running:
		return "RUNNING"
	case svc.ContinuePending:
		return "CONTINUE_PENDING"
	case svc.PausePending:
		return "PAUSE_PENDING"
	case svc.Paused:
		return "PAUSED"
	}
	return fmt.Sprintf("UNKNOWN_%d", state)
}

// remove останавливает и удаляет службу name, если она есть, и ждёт, пока SCM
// перестанет её показывать (удаление службы в Windows асинхронное).
func remove(m *mgr.Mgr, name string, timeout time.Duration) error {
	s, err := m.OpenService(name)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return nil
		}
		return fmt.Errorf("открытие службы %s: %w", name, err)
	}
	err = stopAndDelete(s, name, timeout)
	// Дескриптор закрываем до ожидания: пока он открыт, SCM не удаляет службу.
	s.Close()
	if err != nil {
		return err
	}
	deadline := time.Now().Add(timeout)
	for {
		probe, err := m.OpenService(name)
		if err != nil {
			return nil
		}
		probe.Close()
		if time.Now().After(deadline) {
			return fmt.Errorf("служба %s всё ещё удаляется", name)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func stopAndDelete(s *mgr.Service, name string, timeout time.Duration) error {
	st, err := s.Query()
	if err == nil && st.State != svc.Stopped {
		// ERROR_SERVICE_NOT_ACTIVE, если служба успела остановиться, — не беда.
		if _, err := s.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
			return fmt.Errorf("остановка службы %s: %w", name, err)
		}
	}
	deadline := time.Now().Add(timeout)
	for {
		st, err := s.Query()
		if err != nil || st.State == svc.Stopped {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("служба %s не остановилась за %s", name, timeout)
		}
		time.Sleep(200 * time.Millisecond)
	}

	if err := s.Delete(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
		return fmt.Errorf("удаление службы %s: %w", name, err)
	}
	return nil
}

func waitState(s *mgr.Service, want svc.State, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		st, err := s.Query()
		if err != nil {
			return err
		}
		if st.State == want {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("служба %s не перешла в состояние %d", Name, want)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
