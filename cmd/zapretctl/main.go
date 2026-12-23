// zapretctl — Go-обёртка вокруг zapret-discord-youtube: запускает готовый
// движок winws.exe с теми же аргументами, что и general*.bat, управляет
// службой Windows, фильтрами, списками и проверками связи.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"zapretctl/internal/appupdate"
	"zapretctl/internal/autostart"
	"zapretctl/internal/diag"
	"zapretctl/internal/fakes"
	"zapretctl/internal/selfupdate"
	"zapretctl/internal/setup"
	"zapretctl/internal/sitelist"
	"zapretctl/internal/strategy"
	"zapretctl/internal/update"
	"zapretctl/internal/winservice"
	"zapretctl/internal/winws"
	"zapretctl/internal/zapret"
)

const usageText = `zapretctl — Go-обёртка вокруг zapret-discord-youtube (winws.exe + WinDivert).

Использование:
  zapretctl [--root КАТАЛОГ] КОМАНДА [АРГУМЕНТЫ]
  zapretctl                    интерактивное меню (то же, что выбрать .exe)

Команды:
  list                          список стратегий из general*.bat
  dump ИМЯ                      показать развёрнутые аргументы winws.exe
  run ИМЯ                       запустить winws.exe со стратегией (как general.bat)
  start                         запустить установленную службу zapret
  stop                          завершить все winws.exe
  status                        состояние служб zapret/WinDivert и процесса winws.exe
  version                       версия zapretctl
  install ИМЯ                   (пере)создать и запустить службу "zapret" (нужен админ)
  uninstall                     остановить и удалить службу "zapret" (нужен админ)
  game-filter [-tcp ДИАПАЗОН] [-udp ДИАПАЗОН] [off|all|tcp|udp]
                                показать или изменить Game Filter и диапазоны его
                                портов (например 1024-1934,1936-65535)
  ipset-filter [loaded|none|any|cycle]
                                показать или переключить IPSet Filter
  youtube-ws [disabled|ws-fake|ws-disorder|ws-disorder2]
                                показать или переключить режим YouTube WS (2.x)
  fakes [discord|game ИМЯ]      заготовки пакетов *.bin из bin: без аргументов —
                                список и то, какая активна; с discord|game — сделать
                                заготовку ИМЯ (имя или номер) активной
  auto-update-check [on|off|toggle]
                                показать или переключить авто-проверку обновлений
  autostart [on|off]            запуск zapretctl при входе в Windows (HKCU\...\Run, без прав
                                администратора): показать или включить/выключить
  update-ipset                  скачать lists\ipset-all.txt из репозитория Flowseal
  update-lists                  обновить ipset и hostlist/исключения из репозитория
  update-hosts [-apply]         проверить hosts; -apply — заменить блок между маркерами zapretctl
  check-site [-timeout 10s] [-no-add] URL...
                                проверить сайты; если не загружается — добавить домен в
                                list-general-user.txt, а IP — в ipset-all.txt
  check-updates [-open]         сравнить LOCAL_VERSION из service.bat с версией на GitHub
  download-update               скачать zip последнего релиза в utils\updates (без установки)
  auto-update                   автоматически скачать и установить последнюю версию (с бэкапом)
  rollback-update               откатить последнее автообновление
  self-update                   обновить сам zapretctl до последнего релиза
  self-rollback                 вернуть прежнюю версию zapretctl
  test [-all] [-dpi] [-init 5s] [-timeout 5s] [-workers 8] [-host ХОСТ] [ИМЯ...]
                                standard — проверка utils\targets.txt, -dpi — DPI checkers
  diagnose                      неразрушающая диагностика
  clear-discord-cache           очистить кэш Discord всех каналов (закрыв запущенный
                                Discord)
  remove-windivert              остановить и удалить службу WinDivert, если winws.exe
                                не запущен (нужен админ)
  remove-conflicts              удалить конкурирующие обходы: GoodbyDPI,
                                discordfix_zapret, winws1/winws2 (нужен админ)
  enable-timestamps             включить TCP timestamps (нужен админ) (службы, конфликты, hosts, DNS)
  gui                           открыть графическое окно WebView2 (без TCP-портов)
  setup [ПАПКА]                 первая настройка: скачать последний релиз
                                zapret-discord-youtube в ПАПКУ (по умолчанию
                                %ProgramData%\zapretctl\zapret) и перенести файлы
                                zapretctl в %ProgramData\zapretctl
  menu                          интерактивное меню
  help                          эта справка
  loghost СТРАТЕГИЯ ЛОГ ДВИЖОК [АРГУМЕНТЫ...]
                                служебная: держит псевдоконсоль движка и пишет его вывод
                                в лог, пока движок работает (запускает сам zapretctl)
  svchost КАТАЛОГ_ЛОГОВ ДВИЖОК [АРГУМЕНТЫ...]
                                служебная: процесс службы «zapret», с логом движка
                                (запускает диспетчер служб)

Глобальные флаги:
  --root КАТАЛОГ   корень zapret (иначе ZAPRET_ROOT, zapretctl.root рядом с exe,
                   текущий каталог, каталог exe)
`

func main() {
	rootFlag := flag.String("root", "", "корень zapret (каталог с bin\\winws.exe)")
	flag.Usage = func() {
		fmt.Fprint(os.Stderr, usageText)
		flag.PrintDefaults()
	}
	flag.Parse()
	args := flag.Args()

	// Служебный процесс лога движка (см. winws.Start): запускается с готовыми
	// путями и корень zapret не ищет. args[1] — имя стратегии для снимка.
	if len(args) >= 4 && args[0] == winws.LogHostCommand {
		if err := winws.LogHost(args[2], args[3], args[4:]); err != nil {
			fmt.Println(winws.HostErrorPrefix + err.Error())
			os.Exit(1)
		}
		return
	}

	if len(args) == 1 && args[0] == "version" {
		fmt.Println("zapretctl", appVersion)
		return
	}

	// Процесс службы Windows «zapret» (см. winservice.Install): диспетчер
	// служб запускает его с готовыми путями — корень zapret не ищется.
	if len(args) >= 4 && args[0] == winws.ServiceHostCommand {
		if err := winws.ServiceHost(winservice.Name, args[1], args[2], args[3:]); err != nil {
			fmt.Fprintln(os.Stderr, "ошибка:", err)
			os.Exit(1)
		}
		return
	}

	// Исправления диагностики не зависят от дистрибутива.
	if len(args) == 1 {
		if kind, ok := diagFixCommands[args[0]]; ok {
			if err := runDiagFix(kind); err != nil {
				fatal(err)
			}
			return
		}
	}

	layout, err := zapret.FindRoot(*rootFlag)
	if err != nil {
		// Дистрибутива нет: setup и окно умеют работать до первой настройки.
		if len(args) > 0 && args[0] == "setup" {
			if err := cmdSetup(args[1:]); err != nil {
				fatal(err)
			}
			return
		}
		if (len(args) == 0 && guiByDefault) || (len(args) == 1 && args[0] == "gui") {
			runGUI(zapret.Layout{})
			return
		}
		err = fmt.Errorf("%w; скачать дистрибутив: zapretctl setup (или положите zapretctl.exe в папку с уже распакованным)", err)
		if len(args) == 0 {
			// exe запущен двойным щелчком: не закрываем окно мгновенно.
			fmt.Fprintln(os.Stderr, "ошибка:", err)
			fmt.Print("Нажмите Enter для выхода...")
			_, _ = fmt.Scanln()
			os.Exit(1)
		}
		fatal(err)
	}

	if len(args) == 0 {
		if guiByDefault {
			runGUI(layout)
		} else {
			runMenu(layout)
		}
		return
	}

	cmd, rest := args[0], args[1:]
	// Файлы *.old.exe остаются от самообновления, пока их кто-то выполняет.
	appupdate.CleanOld()
	switch cmd {
	case "gui":
		runGUI(layout)
		return
	case "setup":
		// Переносить файлы программы из уже работающей установки нельзя: на них
		// может ссылаться установленная служба.
		err = fmt.Errorf("дистрибутив уже найден в %s — setup нужен только при первом запуске", layout.Root)
	case "menu":
		runMenu(layout)
		return
	case "list":
		err = cmdList(layout)
	case "dump":
		err = cmdDump(layout, rest)
	case "run":
		err = cmdRun(layout, rest)
	case "start":
		err = cmdStart()
	case "stop":
		err = stopZapret()
		if err == nil {
			fmt.Println("winws.exe остановлен.")
		}
	case "status":
		err = cmdStatus()
	case "install":
		err = cmdInstall(layout, rest)
	case "uninstall":
		err = winservice.Uninstall()
		if err == nil {
			fmt.Println("служба zapret удалена.")
		}
	case "game-filter":
		err = cmdGameFilter(layout, rest)
	case "ipset-filter":
		err = cmdIpsetFilter(layout, rest)
	case "youtube-ws":
		err = cmdYouTubeWS(layout, rest)
	case "fakes":
		err = cmdFakes(layout, rest)
	case "auto-update-check":
		err = cmdAutoUpdateCheck(layout, rest)
	case "autostart":
		err = cmdAutostart(layout, rest)
	case "update-ipset":
		err = cmdUpdateIpset(layout)
	case "update-lists":
		err = cmdUpdateLists(layout)
	case "check-site":
		err = cmdCheckSite(layout, rest)
	case "update-hosts":
		err = cmdUpdateHosts(layout, rest)
	case "check-updates":
		err = cmdCheckUpdates(layout, rest)
	case "download-update":
		err = cmdDownloadUpdate(layout)
	case "auto-update":
		err = cmdAutoUpdate(layout)
	case "rollback-update":
		err = cmdRollbackUpdate(layout)
	case "self-update":
		err = cmdSelfUpdate(layout)
	case "self-rollback":
		err = cmdSelfRollback(layout)
	case "diagnose":
		err = cmdDiagnose(layout)
	case "test":
		err = cmdTest(layout, rest)
	case "help", "-h", "--help":
		flag.Usage()
	default:
		err = fmt.Errorf("неизвестная команда %q; см. zapretctl help", cmd)
	}
	if err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "ошибка:", err)
	os.Exit(1)
}

func varsFor(l zapret.Layout) strategy.Vars {
	return l.StrategyVars()
}

func loadStrategies(l zapret.Layout) ([]strategy.Strategy, error) {
	list, skipped, err := strategy.LoadDir(l.Root)
	if err != nil {
		return nil, err
	}
	if len(skipped) > 0 {
		fmt.Fprintf(os.Stderr, "предупреждение: пропущены *.bat без запуска winws: %s\n", strings.Join(skipped, ", "))
	}
	return list, nil
}

func findOne(l zapret.Layout, name string) (strategy.Strategy, error) {
	list, err := loadStrategies(l)
	if err != nil {
		return strategy.Strategy{}, err
	}
	s, ok := strategy.Find(list, name)
	if !ok {
		return strategy.Strategy{}, fmt.Errorf("стратегия %q не найдена; список: zapretctl list", name)
	}
	return s, nil
}

func cmdList(l zapret.Layout) error {
	list, err := loadStrategies(l)
	if err != nil {
		return err
	}
	tcp, udp, gf := l.GameFilter()
	fmt.Printf("Корень: %s\n", l.Root)
	fmt.Printf("Game filter: %s (TCP %s, UDP %s)\n", gf, tcp, udp)
	fmt.Printf("IPSet Filter: %s\n", l.IpsetStatus())
	fmt.Printf("Стратегии (%d):\n", len(list))
	for _, s := range list {
		fmt.Printf("  %s\n", s.Name)
	}
	return nil
}

func cmdDump(l zapret.Layout, rest []string) error {
	if len(rest) != 1 {
		return errors.New("использование: zapretctl dump ИМЯ")
	}
	s, err := findOne(l, rest[0])
	if err != nil {
		return err
	}
	fmt.Printf("# %s (%s)\n", s.Name, s.Source)
	fmt.Printf("exe: %s\ncwd: %s\n", l.WinwsPath(), l.Bin)
	for i, a := range s.Expand(varsFor(l)) {
		fmt.Printf("%3d  %s\n", i, a)
	}
	return nil
}

func cmdRun(l zapret.Layout, rest []string) error {
	if len(rest) != 1 {
		return errors.New("использование: zapretctl run ИМЯ")
	}
	s, err := findOne(l, rest[0])
	if err != nil {
		return err
	}
	active, err := serviceActive()
	if err != nil {
		return err
	}
	if active {
		// Работающая служба и ручной движок вместе не нужны: вручную запускаем
		// только вместо неё, а обратно службу поднимает zapretctl start.
		fmt.Println("Служба zapret запущена: вручную движок можно запустить только вместо неё.")
		fmt.Println("После ручного запуска служба не поднимется сама (вернуть её: zapretctl start).")
		if !winservice.IsElevated() {
			return errors.New("для остановки службы нужны права администратора")
		}
		ans, ok := readLine(bufio.NewReader(os.Stdin), "Остановить службу и запустить вручную? [y/N]: ")
		if !ok || !isYes(ans) {
			return errors.New("ручной запуск отменён: служба zapret продолжает работать")
		}
		if err := winservice.Stop(); err != nil {
			return err
		}
		fmt.Println("Служба zapret остановлена.")
	}
	if err := ensureCanRun(); err != nil {
		return err
	}
	if !winservice.IsElevated() {
		fmt.Fprintln(os.Stderr, "предупреждение: winws.exe обычно требует прав администратора")
	}
	if l.AutoUpdateCheckEnabled() {
		// Аналог :check_updates soft из general*.bat: не мешает запуску.
		local, remote, checkErr := fetchVersions(l)
		switch {
		case checkErr != nil:
			fmt.Fprintln(os.Stderr, "предупреждение: проверка обновлений не удалась:", checkErr)
		case local != remote:
			fmt.Printf("Доступна новая версия zapret: %s (у вас %s) — %s%s\n", remote, local, update.ReleasesURL, remote)
		}
	}
	pid, err := winws.Start(l, s.Name, s.Expand(varsFor(l)))
	if err != nil {
		return err
	}
	fmt.Printf("стратегия %q запущена, winws.exe PID %d\n", s.Name, pid)
	return nil
}

func cmdStatus() error {
	for _, name := range []string{winservice.Name, winservice.DivertName} {
		state, installed, err := winservice.Query(name)
		if err != nil {
			fmt.Printf("%-10s ошибка: %v\n", name, err)
			continue
		}
		if !installed {
			fmt.Printf("%-10s не установлена\n", name)
		} else {
			fmt.Printf("%-10s %s\n", name, state)
		}
	}
	if strategy := winservice.Strategy(); strategy != "" {
		fmt.Printf("стратегия службы: %s\n", strategy)
	}
	if winws.Running() {
		fmt.Println("winws.exe   запущен")
	} else {
		fmt.Println("winws.exe   не запущен")
	}
	return nil
}

// cmdStart запускает установленную службу zapret — например, после ручного
// запуска, который её остановил.
func cmdStart() error {
	state, installed, err := winservice.Query(winservice.Name)
	if err != nil {
		return err
	}
	if !installed {
		return errors.New("служба zapret не установлена: zapretctl install ИМЯ")
	}
	if state == "RUNNING" {
		fmt.Println("служба zapret уже запущена.")
		return nil
	}
	if winws.Running() {
		return errors.New("winws.exe уже запущен — сначала остановите его: zapretctl stop")
	}
	if !winservice.IsElevated() {
		return errors.New("запуск службы требует прав администратора")
	}
	if err := winservice.Start(); err != nil {
		return err
	}
	fmt.Println("служба zapret запущена.")
	return nil
}

func cmdInstall(l zapret.Layout, rest []string) error {
	if len(rest) != 1 {
		return errors.New("использование: zapretctl install ИМЯ")
	}
	s, err := findOne(l, rest[0])
	if err != nil {
		return err
	}
	return menuInstall(l, s)
}

func cmdGameFilter(l zapret.Layout, rest []string) error {
	fs := flag.NewFlagSet("game-filter", flag.ContinueOnError)
	tcp := fs.String("tcp", "", "диапазон портов TCP, например 1024-1934,1936-65535 (пусто — не менять)")
	udp := fs.String("udp", "", "диапазон портов UDP (пусто — не менять)")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	mode := strings.ToLower(fs.Arg(0))
	if fs.NArg() > 1 {
		return errors.New("использование: zapretctl game-filter [-tcp ДИАПАЗОН] [-udp ДИАПАЗОН] [off|all|tcp|udp]")
	}
	if *tcp != "" || *udp != "" {
		if *tcp == "" || *udp == "" {
			curTCP, curUDP := l.GameFilterRanges()
			if *tcp == "" {
				*tcp = curTCP
			}
			if *udp == "" {
				*udp = curUDP
			}
		}
		if err := l.SetGameFilterPorts(*tcp, *udp); err != nil {
			return err
		}
	}
	switch mode {
	case "", "off", "all", "tcp", "udp":
		if mode != "" {
			if err := l.SetGameFilter(mode); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("неизвестный режим Game Filter %q (допустимо: off, all, tcp, udp)", mode)
	}
	_, _, status := l.GameFilter()
	tcpRange, udpRange := l.GameFilterRanges()
	fmt.Printf("Game Filter: %s\nДиапазоны портов: TCP %s, UDP %s\n", status, tcpRange, udpRange)
	if mode != "" || *tcp != "" || *udp != "" {
		fmt.Println("Перезапустите zapret (zapretctl stop, затем run/install), чтобы применить.")
	}
	return nil
}

// cmdYouTubeWS показывает или переключает режим YouTube WS (2.x).
func cmdYouTubeWS(l zapret.Layout, rest []string) error {
	usage := "использование: zapretctl youtube-ws [" + strings.Join(zapret.YouTubeWSModes, "|") + "]"
	if len(rest) > 1 {
		return errors.New(usage)
	}
	if len(rest) == 1 {
		if err := l.SetYouTubeWS(rest[0]); err != nil {
			return err
		}
		fmt.Printf("YouTube WS: %s\nПерезапустите zapret, чтобы применить.\n", l.YouTubeWSMode())
		return nil
	}
	mode := l.YouTubeWSMode()
	if mode == "" {
		mode = "доступен только в zapret 2.x"
	}
	fmt.Printf("YouTube WS: %s\n", mode)
	if l.IsV2() {
		fmt.Println("Режимы: " + strings.Join(zapret.YouTubeWSModes, ", "))
	}
	return nil
}

// cmdFakes показывает заготовки пакетов или заменяет активную заготовку для
// Discord / Game Filter — как «Replace Active Fakes» в service.bat.
func cmdFakes(l zapret.Layout, rest []string) error {
	usage := "использование: zapretctl fakes [discord|game ИМЯ]"
	info, err := fakes.List(l.Bin)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		if len(info.Files) == 0 {
			fmt.Printf("В %s нет заготовок *.bin.\n", l.Bin)
		} else {
			fmt.Printf("Заготовки в %s:\n", l.Bin)
			for i, f := range info.Files {
				fmt.Printf("  %2d. %-36s %5d байт\n", i+1, f.Name, f.Size)
			}
		}
		for _, kind := range []fakes.Kind{fakes.Discord, fakes.Game} {
			fmt.Printf("Активна для %s: %s\n", fakes.Names[kind], activeFake(info.Active[kind]))
		}
		fmt.Println("Заменить: zapretctl fakes discord|game ИМЯ_ИЛИ_НОМЕР")
		return nil
	}
	if len(rest) != 2 {
		return errors.New(usage)
	}
	kind := fakes.Kind(strings.ToLower(rest[0]))
	if kind != fakes.Discord && kind != fakes.Game {
		return errors.New(usage)
	}
	name := rest[1]
	if n, err := strconv.Atoi(name); err == nil {
		if n < 1 || n > len(info.Files) {
			return fmt.Errorf("нет заготовки с номером %d", n)
		}
		name = info.Files[n-1].Name
	}
	active, err := fakes.Set(l.Bin, kind, name)
	if err != nil {
		return err
	}
	fmt.Printf("Для %s теперь активна заготовка %s. Перезапустите zapret, чтобы применить.\n", fakes.Names[kind], active)
	return nil
}

func activeFake(name string) string {
	if name == "" {
		return "не совпадает ни с одной заготовкой"
	}
	return name
}

func cmdIpsetFilter(l zapret.Layout, rest []string) error {
	if len(rest) == 0 {
		fmt.Printf("IPSet Filter: %s\n", l.IpsetStatus())
		return nil
	}
	if len(rest) != 1 {
		return errors.New("использование: zapretctl ipset-filter [loaded|none|any|cycle]")
	}
	want := strings.ToLower(rest[0])
	if want == "status" {
		fmt.Printf("IPSet Filter: %s\n", l.IpsetStatus())
		return nil
	}
	if want == "cycle" {
		status, err := l.CycleIpset()
		if err != nil {
			return err
		}
		fmt.Printf("IPSet Filter: %s\nПерезапустите zapret, чтобы применить.\n", status)
		return nil
	}
	switch want {
	case "loaded", "none", "any":
	default:
		return fmt.Errorf("неизвестный режим IPSet Filter %q (допустимо: loaded, none, any, cycle)", want)
	}
	for i := 0; i < 3 && l.IpsetStatus() != want; i++ {
		if _, err := l.CycleIpset(); err != nil {
			return err
		}
	}
	if l.IpsetStatus() != want {
		return fmt.Errorf("не удалось переключить IPSet Filter в %q", want)
	}
	fmt.Printf("IPSet Filter: %s\nПерезапустите zapret, чтобы применить.\n", want)
	return nil
}

func cmdAutoUpdateCheck(l zapret.Layout, rest []string) error {
	set := func(enabled bool) error {
		if l.AutoUpdateCheckEnabled() == enabled {
			return nil
		}
		_, err := l.ToggleAutoUpdateCheck()
		return err
	}
	if len(rest) == 0 {
		fmt.Printf("Auto-Update Check: %s\n", onOff(l.AutoUpdateCheckEnabled()))
		return nil
	}
	if len(rest) != 1 {
		return errors.New("использование: zapretctl auto-update-check [on|off|toggle]")
	}
	switch strings.ToLower(rest[0]) {
	case "toggle":
		if _, err := l.ToggleAutoUpdateCheck(); err != nil {
			return err
		}
	case "on", "enable", "enabled":
		if err := set(true); err != nil {
			return err
		}
	case "off", "disable", "disabled":
		if err := set(false); err != nil {
			return err
		}
	default:
		return fmt.Errorf("неизвестное значение %q (допустимо: on, off, toggle)", rest[0])
	}
	fmt.Printf("Auto-Update Check: %s\n", onOff(l.AutoUpdateCheckEnabled()))
	return nil
}

func onOff(v bool) string {
	if v {
		return "enabled"
	}
	return "disabled"
}

// cmdAutostart показывает, включён ли запуск окна zapretctl при входе в
// Windows, или включает/выключает его — раздел Run текущего пользователя.
func cmdAutostart(l zapret.Layout, rest []string) error {
	on, err := autostart.Enabled()
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		if len(rest) != 1 {
			return errors.New("использование: zapretctl autostart [on|off]")
		}
		switch strings.ToLower(rest[0]) {
		case "on", "enable", "enabled":
			on = true
		case "off", "disable", "disabled":
			on = false
		default:
			return fmt.Errorf("неизвестное значение %q (допустимо: on, off)", rest[0])
		}
		exe, args, err := guiLaunch(l.Root)
		if err != nil {
			return err
		}
		if err := autostart.Set(on, autostart.Command(exe, args...)); err != nil {
			return err
		}
	}
	fmt.Printf("Автозапуск zapretctl: %s\n", onOff(on))
	return nil
}

func cmdUpdateIpset(l zapret.Layout) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res, err := update.Ipset(ctx, l)
	if err != nil {
		return err
	}
	fmt.Printf("ipset-all.txt: %s.\n", res.Summary())
	return nil
}

func cmdUpdateLists(l zapret.Layout) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	res, err := update.UpdateLists(ctx, l)
	if err != nil {
		return err
	}
	fmt.Printf("ipset-all.txt: %s.\n", res.Ipset.Summary())
	for _, u := range res.Hosts {
		fmt.Printf("%s: %s.\n", u.Name, u.Summary())
	}
	if res.Backup != "" {
		fmt.Printf("Прежние файлы: %s\n", res.Backup)
	}
	fmt.Println("Списки обновлены. Перезапустите zapret, чтобы применить изменения.")
	return nil
}

func cmdCheckSite(l zapret.Layout, rest []string) error {
	fs := flag.NewFlagSet("check-site", flag.ContinueOnError)
	timeout := fs.Duration("timeout", 10*time.Second, "таймаут проверки одного сайта")
	noAdd := fs.Bool("no-add", false, "только проверить, не менять списки")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	urls := fs.Args()
	if len(urls) == 0 {
		return errors.New("использование: zapretctl check-site [-timeout 10s] [-no-add] URL...")
	}
	reports, err := sitelist.Check(context.Background(), l, urls, sitelist.DefaultOptions(*timeout, !*noAdd))
	if err != nil {
		return err
	}
	for _, r := range reports {
		label := "FAIL"
		switch {
		case r.Reachable:
			label = "OK"
		case r.Excluded:
			label = "SKIP"
		case r.AddedHost || len(r.AddedIPs) > 0:
			label = "ADD"
		}
		host := r.Host
		if host == "" {
			host = r.Input
		}
		fmt.Printf("[%-4s] %s — %s\n", label, host, r.Probe)
		if r.Message != "" {
			fmt.Printf("       %s\n", r.Message)
		}
		if r.Error != "" {
			fmt.Printf("       ошибка: %s\n", r.Error)
		}
	}
	return nil
}

func cmdUpdateHosts(l zapret.Layout, rest []string) error {
	fs := flag.NewFlagSet("update-hosts", flag.ContinueOnError)
	apply := fs.Bool("apply", false, "автоматически обновить блок в hosts (нужны права администратора)")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	return runUpdateHosts(l, *apply)
}

// runUpdateHosts — общая часть CLI и меню. Без apply только считает изменения
// и сохраняет скачанный блок в utils\hosts.update.txt; с apply вливает его в
// hosts между маркерами zapretctl, сохраняя чужие записи блока.
func runUpdateHosts(l zapret.Layout, apply bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	block, err := update.FetchHosts(ctx)
	if err != nil {
		return err
	}
	hostsPath := update.HostsPath()
	existing, err := os.ReadFile(hostsPath)
	if err != nil {
		return fmt.Errorf("чтение %s: %w", hostsPath, err)
	}
	res, err := update.HostsUpdate(l, existing, block)
	if err != nil {
		return err
	}
	if !res.Changed {
		fmt.Printf("hosts в порядке: записи из репозитория уже присутствуют (%s).\n", hostsPath)
		return nil
	}
	candidate := filepath.Join(l.Utils, "hosts.update.txt")
	if err := os.WriteFile(candidate, block, 0o644); err != nil {
		return err
	}
	fmt.Printf("hosts требует обновления: %s.\n", res.Summary())
	fmt.Printf("Скачанный блок сохранён: %s\n", candidate)
	if !apply {
		fmt.Println("Чтобы обновить блок автоматически (нужен админ): zapretctl update-hosts -apply")
		return nil
	}
	if !winservice.IsElevated() {
		return errors.New("для изменения hosts нужны права администратора: перезапустите консоль от имени администратора")
	}
	backup, _, err := update.ApplyHosts(l, hostsPath, block)
	if err != nil {
		return err
	}
	fmt.Printf("Блок hosts обновлён: %s. Резервная копия: %s\n", hostsPath, backup)
	return nil
}

func fetchVersions(l zapret.Layout) (local, remote string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return update.CheckVersion(ctx, l.Root)
}

func cmdCheckUpdates(l zapret.Layout, rest []string) error {
	fs := flag.NewFlagSet("check-updates", flag.ContinueOnError)
	open := fs.Bool("open", false, "открыть страницу загрузки в браузере, если есть новая версия")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	local, remote, err := fetchVersions(l)
	if err != nil {
		return err
	}
	if local == remote {
		fmt.Printf("Установлена последняя версия: %s\n", local)
		return appUpdateHint()
	}
	fmt.Printf("Доступна новая версия: %s (установлена %s)\n", remote, local)
	fmt.Printf("Release page: %s%s\nDownload: %s\n", update.ReleasesURL, remote, update.LatestURL)
	if *open {
		if err := openURL(update.LatestURL); err != nil {
			return fmt.Errorf("открытие браузера: %w", err)
		}
	}
	return appUpdateHint()
}

// appUpdateHint сообщает, если для самого zapretctl есть более новый релиз.
func appUpdateHint() error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	info, err := appupdate.CheckLatest(ctx)
	if err != nil {
		return err
	}
	if newer, _ := appupdate.IsNewer(info.Version, appVersion); newer {
		fmt.Printf("Доступна новая версия zapretctl: %s (у вас %s) — zapretctl self-update\n", info.Version, appVersion)
	}
	return nil
}

func logToConsole(format string, args ...any) {
	fmt.Printf(format+"\n", args...)
}

// cmdSetup — первая настройка: скачивает последний релиз дистрибутива в папку
// rest (по умолчанию %ProgramData%\zapretctl\zapret) и переносит файлы
// программы в %ProgramData\zapretctl.
func cmdSetup(rest []string) error {
	if len(rest) > 1 {
		return errors.New("использование: zapretctl setup [ПАПКА]")
	}
	progressing := false // строка прогресса скачки ждёт перевода строки
	newline := func() {
		if progressing {
			fmt.Println()
			progressing = false
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	info, err := setup.Install(ctx, strings.Join(rest, ""), func(format string, args ...any) {
		newline()
		logToConsole(format, args...)
	}, func(done, total int64) {
		if total > 0 {
			progressing = true
			fmt.Printf("\rСкачано %.1f из %.1f МБ", float64(done)/1048576, float64(total)/1048576)
		}
	})
	newline()
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("запись в %s: %w — перезапустите консоль от имени администратора", setup.HomeDir(), err)
		}
		return err
	}
	fmt.Printf("Дистрибутив %s установлен в %s.\n", info.Tag, info.Root)
	if info.Shortcut != "" {
		fmt.Println("Ярлык zapretctl — в меню «Пуск».")
	}
	exe, args := setup.LaunchExe(info)
	fmt.Printf("Окно управления: %s\n", strings.Join(append([]string{exe}, args...), " "))
	return nil
}

// cmdSelfUpdate обновляет файлы zapretctl до последнего релиза.
func cmdSelfUpdate(l zapret.Layout) error {
	res, err := appupdate.Install(context.Background(), l, appVersion, logToConsole)
	if errors.Is(err, appupdate.ErrAlreadyLatest) {
		fmt.Printf("Установлена последняя версия zapretctl: %s\n", res.To)
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Println("Открытое окно zapretctl перезапустите. Служба и движок не перезапускались:")
	fmt.Println("для них новая версия вступит в силу при следующем запуске.")
	fmt.Println("Вернуть прежнюю версию: zapretctl self-rollback")
	return nil
}

// cmdSelfRollback возвращает прежнюю версию zapretctl из резервной копии.
func cmdSelfRollback(l zapret.Layout) error {
	if _, err := appupdate.Rollback(l, appVersion, logToConsole); err != nil {
		return err
	}
	fmt.Println("Открытое окно zapretctl перезапустите.")
	return nil
}

func openURL(url string) error {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

// stopZapret останавливает службу zapret (если она запущена) и все winws.exe.
func stopZapret() error {
	state, installed, _ := winservice.Query(winservice.Name)
	if installed && (strings.EqualFold(state, "RUNNING") || strings.EqualFold(state, "START_PENDING")) {
		if err := winservice.Stop(); err != nil {
			return err
		}
	}
	return winws.StopAll()
}

func cmdDiagnose(l zapret.Layout) error {
	checks := diag.Run(l)
	for _, c := range checks {
		mark := "OK"
		switch c.Status {
		case "warn":
			mark = "WARN"
		case "fail":
			mark = "FAIL"
		}
		fmt.Printf("[%-4s] %s", mark, c.Title)
		if c.Detail != "" {
			fmt.Printf(" — %s", c.Detail)
		}
		fmt.Println()
		if c.Link != "" {
			fmt.Printf("         %s\n", c.Link)
		}
	}
	return nil
}

// diagFixCommands — исправления из диагностики, доступные без дистрибутива;
// значение — имя действия для diag.Fix. В GUI те же действия — кнопки на
// вкладке «Диагностика».
var diagFixCommands = map[string]string{
	"clear-discord-cache": "clear-discord-cache",
	"remove-windivert":    "delete-windivert",
	"remove-conflicts":    "remove-conflicts",
	"enable-timestamps":   "enable-timestamps",
}

func runDiagFix(kind string) error {
	message, err := diag.Fix(kind)
	if errors.Is(err, diag.ErrNeedAdmin) {
		return fmt.Errorf("%w — перезапустите консоль от имени администратора", err)
	}
	if err != nil {
		return err
	}
	fmt.Println(message)
	return nil
}

func cmdDownloadUpdate(l zapret.Layout) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	res, err := update.DownloadLatest(ctx, l, func(done, total int64) {
		if total > 0 {
			fmt.Printf("\rСкачано %.1f из %.1f МБ", float64(done)/1048576, float64(total)/1048576)
		}
	})
	if err != nil {
		return err
	}
	fmt.Printf("\nАрхив сохранён: %s (%d байт)\nSHA-256: %s\nРядом сохранён .sha256.\n",
		res.Path, res.Size, res.SHA256)
	fmt.Println("Распакуйте архив вручную в новый каталог; текущая сборка не изменялась.")
	return nil
}

func cmdAutoUpdate(l zapret.Layout) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	res, err := selfupdate.InstallLatest(ctx, l, func(format string, args ...any) {
		fmt.Printf(format+"\n", args...)
	})
	if err != nil {
		if errors.Is(err, selfupdate.ErrNeedAdmin) {
			return fmt.Errorf("%w — перезапустите консоль от имени администратора", err)
		}
		return err
	}
	if res.AlreadyLatest {
		fmt.Println(res.Message)
	}
	return nil
}

func cmdRollbackUpdate(l zapret.Layout) error {
	_, err := selfupdate.RollbackLast(l, func(format string, args ...any) {
		fmt.Printf(format+"\n", args...)
	})
	if err != nil {
		if errors.Is(err, selfupdate.ErrNeedAdmin) {
			return fmt.Errorf("%w — перезапустите консоль от имени администратора", err)
		}
		return err
	}
	return nil
}
