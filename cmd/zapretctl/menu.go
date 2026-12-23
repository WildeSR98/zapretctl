package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"zapretctl/internal/strategy"
	"zapretctl/internal/update"
	"zapretctl/internal/winservice"
	"zapretctl/internal/zapret"
)

// runMenu — интерактивное меню для запуска zapretctl.exe двойным щелчком,
// аналог меню service.bat. Ошибки отдельных пунктов не завершают программу.
func runMenu(l zapret.Layout) {
	in := bufio.NewReader(os.Stdin)
	version, err := update.LocalVersion(l.Root)
	if err != nil {
		version = "?"
	}

	for {
		_, _, gameStatus := l.GameFilter()
		auto := "disabled"
		if l.AutoUpdateCheckEnabled() {
			auto = "enabled"
		}
		youtubeWS := l.YouTubeWSMode()
		if youtubeWS == "" {
			youtubeWS = "недоступен"
		}
		fmt.Println()
		fmt.Printf("  ZAPRET SERVICE MANAGER v%s (zapretctl)\n", version)
		fmt.Println("  ----------------------------------------")
		fmt.Printf("  Корень: %s\n", l.Root)
		fmt.Println("  :: СЛУЖБА")
		fmt.Println("      1. Установить службу")
		fmt.Println("      2. Удалить службу")
		fmt.Println("      3. Проверить статус")
		fmt.Println("  :: НАСТРОЙКИ")
		fmt.Printf("      4. Game Filter          [%s]\n", gameStatus)
		fmt.Printf("      5. IPSet Filter         [%s]\n", l.IpsetStatus())
		fmt.Printf("      6. Auto-Update Check    [%s]\n", auto)
		fmt.Printf("      7. YouTube WS           [%s]\n", youtubeWS)
		fmt.Println("  :: ОБНОВЛЕНИЯ")
		fmt.Println("      8. Обновить IPSet List")
		fmt.Println("      9. Обновить Hosts File")
		fmt.Println("     10. Проверить обновления")
		fmt.Println("  :: ИНСТРУМЕНТЫ")
		fmt.Println("     11. Запустить тесты")
		fmt.Println("  ----------------------------------------")
		fmt.Println("      0. Выход")

		choice, ok := readLine(in, "  Выберите пункт (0-11): ")
		if !ok {
			return
		}
		switch choice {
		case "0":
			return
		case "1":
			s, ok := menuPickStrategy(in, l)
			if !ok {
				continue
			}
			if err := menuInstall(l, s); err != nil {
				fmt.Println("  ошибка:", err)
			}
		case "2":
			if err := winservice.Uninstall(); err != nil {
				fmt.Println("  ошибка:", err)
			} else {
				fmt.Println("  Служба zapret удалена.")
			}
		case "3":
			if err := cmdStatus(); err != nil {
				fmt.Println("  ошибка:", err)
			}
		case "4":
			menuGameFilter(in, l)
		case "5":
			status, err := l.CycleIpset()
			if err != nil {
				fmt.Println("  ошибка:", err)
			} else {
				fmt.Printf("  IPSet Filter: %s (перезапустите zapret, чтобы применить)\n", status)
			}
		case "6":
			enabled, err := l.ToggleAutoUpdateCheck()
			if err != nil {
				fmt.Println("  ошибка:", err)
			} else if enabled {
				fmt.Println("  Auto-Update Check: enabled")
			} else {
				fmt.Println("  Auto-Update Check: disabled")
			}
		case "7":
			menuYouTubeWS(in, l)
		case "8":
			if err := cmdUpdateIpset(l); err != nil {
				fmt.Println("  ошибка:", err)
			}
		case "9":
			ans, ok := readLine(in, "  Автоматически обновить блок в hosts? (y/N, Enter — только скачать): ")
			if !ok {
				continue
			}
			apply := isYes(ans)
			if err := runUpdateHosts(l, apply); err != nil {
				fmt.Println("  ошибка:", err)
			}
		case "10":
			menuCheckUpdates(in, l)
		case "11":
			menuRunTests(in, l)
		default:
			fmt.Println("  Неверный выбор.")
		}
	}
}

func readLine(in *bufio.Reader, prompt string) (string, bool) {
	fmt.Print(prompt)
	s, err := in.ReadString('\n')
	s = strings.TrimSpace(s)
	if err != nil && s == "" {
		return "", false
	}
	return s, true
}

func isYes(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "y", "yes", "д", "да":
		return true
	}
	return false
}

func menuPickStrategy(in *bufio.Reader, l zapret.Layout) (strategy.Strategy, bool) {
	list, err := loadStrategies(l)
	if err != nil {
		fmt.Println("  ошибка:", err)
		return strategy.Strategy{}, false
	}
	for i, s := range list {
		fmt.Printf("  %2d. %s\n", i+1, s.Name)
	}
	line, ok := readLine(in, "  Номер или имя стратегии (Enter — отмена): ")
	if !ok || line == "" {
		return strategy.Strategy{}, false
	}
	if n, err := strconv.Atoi(line); err == nil {
		if n >= 1 && n <= len(list) {
			return list[n-1], true
		}
		fmt.Println("  Нет стратегии с таким номером.")
		return strategy.Strategy{}, false
	}
	s, ok := strategy.Find(list, line)
	if !ok {
		fmt.Printf("  Стратегия %q не найдена.\n", line)
	}
	return s, ok
}

func menuInstall(l zapret.Layout, s strategy.Strategy) error {
	if !winservice.IsElevated() {
		return fmt.Errorf("установка службы требует прав администратора")
	}
	if err := winservice.Install(l, s.Name, s.Expand(varsFor(l))); err != nil {
		return err
	}
	fmt.Printf("  Служба %q установлена со стратегией %q и запущена (автозапуск).\n", winservice.Name, s.Name)
	return nil
}

func menuGameFilter(in *bufio.Reader, l zapret.Layout) {
	fmt.Println("  Режим Game Filter:")
	fmt.Println("    0. Выключить")
	fmt.Println("    1. TCP и UDP")
	fmt.Println("    2. Только TCP")
	fmt.Println("    3. Только UDP")
	tcpRange, udpRange := l.GameFilterRanges()
	fmt.Printf("    4. Диапазоны портов (TCP %s, UDP %s)\n", tcpRange, udpRange)
	line, ok := readLine(in, "  Выберите режим (Enter — отмена): ")
	if !ok || line == "" {
		return
	}
	if line == "4" {
		menuGameFilterPorts(in, l)
		return
	}
	mode := map[string]string{"0": "off", "1": "all", "2": "tcp", "3": "udp"}[line]
	if mode == "" {
		fmt.Println("  Неверный выбор.")
		return
	}
	if err := l.SetGameFilter(mode); err != nil {
		fmt.Println("  ошибка:", err)
		return
	}
	_, _, status := l.GameFilter()
	fmt.Printf("  Game Filter: %s (перезапустите zapret, чтобы применить)\n", status)
}

// menuGameFilterPorts задаёт диапазоны портов Game Filter; Enter оставляет
// текущее значение — как «Change port range» в service.bat.
func menuGameFilterPorts(in *bufio.Reader, l zapret.Layout) {
	tcpRange, udpRange := l.GameFilterRanges()
	line, ok := readLine(in, fmt.Sprintf("  Порты TCP, например 1024-1934,1936-65535 (Enter — оставить %s): ", tcpRange))
	if !ok {
		return
	}
	if line != "" {
		tcpRange = line
	}
	line, ok = readLine(in, fmt.Sprintf("  Порты UDP (Enter — оставить %s): ", udpRange))
	if !ok {
		return
	}
	if line != "" {
		udpRange = line
	}
	if err := l.SetGameFilterPorts(tcpRange, udpRange); err != nil {
		fmt.Println("  ошибка:", err)
		return
	}
	fmt.Println("  Диапазоны портов сохранены (перезапустите zapret, чтобы применить)")
}

func menuYouTubeWS(in *bufio.Reader, l zapret.Layout) {
	current := l.YouTubeWSMode()
	for i, m := range zapret.YouTubeWSModes {
		mark := " "
		if m == current {
			mark = "*"
		}
		fmt.Printf("  %2d. %s %s\n", i+1, mark, m)
	}
	line, ok := readLine(in, "  Номер режима (Enter — отмена): ")
	if !ok || line == "" {
		return
	}
	n, err := strconv.Atoi(line)
	if err != nil || n < 1 || n > len(zapret.YouTubeWSModes) {
		fmt.Println("  Неверный выбор.")
		return
	}
	if err := l.SetYouTubeWS(zapret.YouTubeWSModes[n-1]); err != nil {
		fmt.Println("  ошибка:", err)
		return
	}
	fmt.Printf("  YouTube WS: %s (перезапустите zapret, чтобы применить)\n", l.YouTubeWSMode())
}

func menuCheckUpdates(in *bufio.Reader, l zapret.Layout) {
	local, remote, err := fetchVersions(l)
	if err != nil {
		fmt.Println("  ошибка:", err)
		return
	}
	if local == remote {
		fmt.Printf("  Установлена последняя версия: %s\n", local)
		return
	}
	fmt.Printf("  Доступна новая версия: %s (установлена %s)\n", remote, local)
	fmt.Printf("  Release page: %s%s\n", update.ReleasesURL, remote)
	fmt.Printf("  Download: %s\n", update.LatestURL)
	ans, ok := readLine(in, "  Открыть страницу загрузки в браузере? (y/N): ")
	if ok && isYes(ans) {
		if err := openURL(update.LatestURL); err != nil {
			fmt.Println("  ошибка:", err)
		}
	}
}

func menuRunTests(in *bufio.Reader, l zapret.Layout) {
	line, ok := readLine(in, "  Режим: 1 — standard tests, 2 — DPI checkers (Enter — отмена): ")
	if !ok || line == "" {
		return
	}
	mode := ""
	switch line {
	case "1":
		mode = "standard"
	case "2":
		mode = "dpi"
	default:
		fmt.Println("  Неверный выбор.")
		return
	}

	list, err := loadStrategies(l)
	if err != nil {
		fmt.Println("  ошибка:", err)
		return
	}
	for i, s := range list {
		fmt.Printf("  %2d. %s\n", i+1, s.Name)
	}
	line, ok = readLine(in, "  Стратегии: Enter — все, иначе номера или имена через запятую: ")
	if !ok {
		return
	}
	opt := testOptions{mode: mode, all: line == "", init: 5 * time.Second, timeout: 5 * time.Second, workers: 8}
	if line != "" {
		for _, token := range strings.Split(line, ",") {
			token = strings.TrimSpace(token)
			if token == "" {
				continue
			}
			if n, err := strconv.Atoi(token); err == nil {
				if n >= 1 && n <= len(list) {
					opt.names = append(opt.names, list[n-1].Name)
					continue
				}
			} else if s, ok := strategy.Find(list, token); ok {
				opt.names = append(opt.names, s.Name)
				continue
			}
			fmt.Printf("  Стратегия %q не найдена.\n", token)
			return
		}
		if len(opt.names) == 0 {
			opt.all = true
		}
	}
	if err := runTests(l, opt); err != nil {
		fmt.Println("  ошибка:", err)
	}
}
