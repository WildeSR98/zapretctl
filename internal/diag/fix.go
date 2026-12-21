package diag

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"zapretctl/internal/winproc"
	"zapretctl/internal/winservice"
	"zapretctl/internal/winws"
	"zapretctl/internal/zapret"
)

var conflictServices = []string{"goodbyedpi", "discordfix_zapret", "winws1", "winws2"}

// Fix выполняет явно выбранное пользователем исправление. Все действия требуют
// прав администратора. kind: delete-windivert, remove-conflicts,
// enable-timestamps, clear-discord-cache.
func Fix(layout zapret.Layout, kind string) (string, error) {
	if !winservice.IsElevated() {
		return "", errors.New("требуются права администратора")
	}
	switch kind {
	case "delete-windivert":
		if winws.Running() {
			return "", errors.New("winws.exe запущен — сначала остановите zapret")
		}
		st, installed, _ := winservice.Query("WinDivert")
		if !installed {
			return "Служба WinDivert не установлена — нечего удалять.", nil
		}
		if !strings.EqualFold(st, "STOPPED") {
			_, _ = scRun("stop", "WinDivert")
		}
		if _, err := scRun("delete", "WinDivert"); err != nil {
			return "", fmt.Errorf("не удалось удалить WinDivert: %w", err)
		}
		return "Служба WinDivert остановлена и удалена.", nil
	case "remove-conflicts":
		var done []string
		for _, n := range conflictServices {
			if _, installed, _ := winservice.Query(n); !installed {
				continue
			}
			_, _ = scRun("stop", n)
			if _, err := scRun("delete", n); err != nil {
				return "", fmt.Errorf("удаление %s: %w", n, err)
			}
			done = append(done, n)
		}
		if len(done) == 0 {
			return "Конкурирующие службы не найдены.", nil
		}
		return "Остановлены и удалены: " + strings.Join(done, ", "), nil
	case "enable-timestamps":
		out, err := winproc.Hide(exec.Command("netsh", "interface", "tcp", "set", "global", "timestamps=enabled")).CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("netsh: %w: %s", err, strings.TrimSpace(string(out)))
		}
		return "TCP timestamps включены.", nil
	case "clear-discord-cache":
		base := filepath.Join(os.Getenv("APPDATA"), "discord")
		if os.Getenv("APPDATA") == "" {
			return "", errors.New("APPDATA не задан")
		}
		removed := 0
		for _, sub := range []string{"Cache", "Code Cache", "GPUCache"} {
			p := filepath.Join(base, sub)
			if _, err := os.Stat(p); err != nil {
				continue
			}
			if err := os.RemoveAll(p); err != nil {
				return "", fmt.Errorf("очистка %s: %w", p, err)
			}
			removed++
		}
		if removed == 0 {
			return "Каталоги кэша Discord не найдены.", nil
		}
		return fmt.Sprintf("Очищено каталогов кэша Discord: %d. Если Discord был запущен, перезапустите его.", removed), nil
	default:
		return "", fmt.Errorf("неизвестное действие диагностики %q", kind)
	}
}

func scRun(args ...string) (string, error) {
	out, err := winproc.Hide(exec.Command("sc", args...)).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}
