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
)

var conflictServices = []string{"goodbyedpi", "discordfix_zapret", "winws1", "winws2"}

// ErrNeedAdmin — действие требует прав администратора.
var ErrNeedAdmin = errors.New("требуются права администратора")

// Fix выполняет явно выбранное пользователем исправление. kind:
// delete-windivert, remove-conflicts, enable-timestamps (нужен администратор)
// или clear-discord-cache (хватает прав пользователя).
func Fix(kind string) (string, error) {
	if kind != "clear-discord-cache" && !winservice.IsElevated() {
		return "", ErrNeedAdmin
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
		return clearDiscordCache()
	default:
		return "", fmt.Errorf("неизвестное действие диагностики %q", kind)
	}
}

// discordFlavours — каналы Discord, как в диагностике service.bat.
var discordFlavours = []struct{ exe, dir string }{
	{"Discord.exe", "discord"},
	{"DiscordPTB.exe", "discordptb"},
	{"DiscordCanary.exe", "discordcanary"},
	{"DiscordDevelopment.exe", "discorddevelopment"},
}

// clearDiscordCache удаляет Cache, Code Cache и GPUCache всех установленных
// каналов Discord, предварительно закрыв запущенный Discord, — как
// :clear_discord_cache в service.bat.
func clearDiscordCache() (string, error) {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return "", errors.New("APPDATA не задан")
	}
	var cleared, closed []string
	for _, f := range discordFlavours {
		base := filepath.Join(appData, f.dir)
		if st, err := os.Stat(base); err != nil || !st.IsDir() {
			continue
		}
		var caches []string
		for _, sub := range []string{"Cache", "Code Cache", "GPUCache"} {
			if _, err := os.Stat(filepath.Join(base, sub)); err == nil {
				caches = append(caches, sub)
			}
		}
		if len(caches) == 0 {
			continue
		}
		// Пока Discord работает, файлы кэша могут быть заняты.
		if processRunning(f.exe) {
			out, err := winproc.Hide(exec.Command("taskkill", "/IM", f.exe, "/F")).CombinedOutput()
			if err != nil {
				return "", fmt.Errorf("не удалось закрыть %s: %w: %s", f.exe, err, strings.TrimSpace(string(out)))
			}
			closed = append(closed, f.exe)
		}
		for _, sub := range caches {
			if err := os.RemoveAll(filepath.Join(base, sub)); err != nil {
				return "", fmt.Errorf("очистка %s: %w", filepath.Join(base, sub), err)
			}
		}
		cleared = append(cleared, f.dir)
	}
	if len(cleared) == 0 {
		return "Каталоги кэша Discord не найдены.", nil
	}
	message := "Очищен кэш Discord: " + strings.Join(cleared, ", ") + "."
	if len(closed) > 0 {
		message += " Запущенный Discord (" + strings.Join(closed, ", ") + ") был закрыт — запустите его заново."
	}
	return message, nil
}

func scRun(args ...string) (string, error) {
	out, err := winproc.Hide(exec.Command("sc", args...)).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}
