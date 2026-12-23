package main

import (
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"

	"zapretctl/internal/autostart"
	"zapretctl/internal/settings"
)

// TestSetAutostartAndRecommend: автозапуск пишется во временный раздел Run и
// удаляется оттуда; рекомендация тестов хранится в настройках дистрибутива.
func TestSetAutostartAndRecommend(t *testing.T) {
	l := apiTestLayout(t)

	parent := `Software\zapretctl-test-` + strings.ReplaceAll(t.Name(), "/", "-")
	oldKey := autostart.Key
	autostart.Key = parent + `\Run`
	t.Cleanup(func() {
		registry.DeleteKey(registry.CURRENT_USER, autostart.Key)
		if err := registry.DeleteKey(registry.CURRENT_USER, parent); err != nil {
			t.Errorf("временный раздел %s не удалён: %v", parent, err)
		}
		autostart.Key = oldKey
	})

	if on, _ := autostart.Enabled(); on {
		t.Fatal("автозапуск оказался включён до теста")
	}
	if err := setAutostart(l, true); err != nil {
		t.Fatalf("включение: %v", err)
	}
	if on, _ := autostart.Enabled(); !on {
		t.Fatal("после включения автозапуск не включён")
	}
	if err := setAutostart(l, false); err != nil {
		t.Fatalf("выключение: %v", err)
	}
	if on, _ := autostart.Enabled(); on {
		t.Error("после выключения автозапуск остался включён")
	}

	recommendTests(l, true)
	if cfg, _ := settings.Load(l); !cfg.TestsRecommended {
		t.Error("рекомендация тестов не сохранилась")
	}
	recommendTests(l, false)
	if cfg, _ := settings.Load(l); cfg.TestsRecommended {
		t.Error("рекомендация тестов не снята")
	}
}

// TestNotifyJobFinished: уведомление показывается только для свёрнутого окна
// и не падает без трея.
func TestNotifyJobFinished(t *testing.T) {
	j := &guiJob{Title: "Тесты", State: "done", Err: ""}
	windowHidden.Store(false)
	notifyJobFinished(j) // окно на экране: ничего не происходит
	windowHidden.Store(true)
	notifyJobFinished(j) // трей не запущен: trayNotify молча выходит
	windowHidden.Store(false)
}
