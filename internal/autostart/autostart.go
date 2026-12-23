// Package autostart — запуск zapretctl при входе в Windows через раздел Run
// текущего пользователя (HKCU). Права администратора не нужны.
package autostart

import (
	"errors"
	"strings"
	"syscall"

	"golang.org/x/sys/windows/registry"
)

var (
	// Key — подраздел реестра, Value — имя параметра. Переменные, чтобы
	// тесты работали с временным разделом, а не с настоящим Run.
	Key   = `Software\Microsoft\Windows\CurrentVersion\Run`
	Value = "zapretctl"
)

// Enabled сообщает, записан ли запуск.
func Enabled() (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, Key, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer key.Close()
	_, _, err = key.GetStringValue(Value)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// Set включает запуск с командной строкой command или выключает его.
func Set(enable bool, command string) error {
	if !enable {
		key, err := registry.OpenKey(registry.CURRENT_USER, Key, registry.SET_VALUE)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		defer key.Close()
		err = key.DeleteValue(Value)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, Key, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetStringValue(Value, command)
}

// Command собирает командную строку запуска exe с аргументами args.
func Command(exe string, args ...string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, syscall.EscapeArg(exe))
	for _, arg := range args {
		parts = append(parts, syscall.EscapeArg(arg))
	}
	return strings.Join(parts, " ")
}
