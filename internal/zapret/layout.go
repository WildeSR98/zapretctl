// Package zapret знает, как устроен каталог Flowseal/zapret-discord-youtube:
// где лежит winws.exe, списки, утилиты и текущий режим Game Filter.
package zapret

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"zapretctl/internal/strategy"
)

// FullPortRange и NoPorts повторяют значения из service.bat.
const (
	FullPortRange = "1024-65535"
	NoPorts       = "12"
)

// IpsetNoneMarker — фиктивный адрес, которым service.bat помечает режим
// «IPSet Filter: none».
const IpsetNoneMarker = "203.0.113.113/32"

// Layout — пути одной установки zapret.
type Layout struct {
	Root  string
	Bin   string
	Lists string
	Utils string
}

// IsV2 сообщает, что установлена сборка 2.x с движком winws2.exe и Lua.
func (l Layout) IsV2() bool {
	st, err := os.Stat(filepath.Join(l.Bin, "winws2.exe"))
	return err == nil && !st.IsDir()
}

// WinwsPath возвращает путь к движку: в 2.x это winws2.exe, в 1.x — winws.exe.
func (l Layout) WinwsPath() string {
	if l.IsV2() {
		return filepath.Join(l.Bin, "winws2.exe")
	}
	return filepath.Join(l.Bin, "winws.exe")
}

// RootFile — файл рядом с exe, в котором записан каталог zapret. Его пишет
// setup, перенося exe в ProgramData: дистрибутив лежит не рядом, и без
// указателя exe его не найдёт.
const RootFile = "zapretctl.root"

// FindRoot ищет каталог zapret: explicit > ZAPRET_ROOT > zapretctl.root рядом
// с exe > текущий каталог > каталог exe > его родитель. Корнем считается
// каталог с bin\winws.exe.
func FindRoot(explicit string) (Layout, error) {
	fromEnv := explicit == "" && os.Getenv("ZAPRET_ROOT") != ""
	var candidates []string
	switch {
	case explicit != "":
		candidates = append(candidates, explicit)
	case fromEnv:
		candidates = append(candidates, os.Getenv("ZAPRET_ROOT"))
	default:
		if exe, err := os.Executable(); err == nil {
			if pointer, err := os.ReadFile(filepath.Join(filepath.Dir(exe), RootFile)); err == nil {
				if dir := strings.TrimSpace(string(pointer)); dir != "" {
					candidates = append(candidates, dir)
				}
			}
		}
		if wd, err := os.Getwd(); err == nil {
			candidates = append(candidates, wd)
		}
		if exe, err := os.Executable(); err == nil {
			dir := filepath.Dir(exe)
			candidates = append(candidates, dir, filepath.Dir(dir))
		}
	}
	for _, c := range candidates {
		abs, err := filepath.Abs(c)
		if err != nil {
			continue
		}
		l := Layout{
			Root:  abs,
			Bin:   filepath.Join(abs, "bin"),
			Lists: filepath.Join(abs, "lists"),
			Utils: filepath.Join(abs, "utils"),
		}
		if st, err := os.Stat(l.WinwsPath()); err == nil && !st.IsDir() {
			return l, nil
		}
		if explicit != "" || fromEnv {
			break
		}
	}
	return Layout{}, fmt.Errorf("не найден bin\\winws.exe; укажите --root или ZAPRET_ROOT")
}

// GameFilter читает utils\game_filter.enabled и возвращает диапазоны портов
// TCP/UDP и человекочитаемое состояние — как :game_switch_status в service.bat.
// Неизвестное содержимое файла трактуем как «выключено».
func (l Layout) GameFilter() (tcp, udp, status string) {
	tcpRange, udpRange, mode := l.gameFilterSettings()
	switch mode {
	case "all":
		return tcpRange, udpRange, "enabled (TCP and UDP)"
	case "tcp":
		return tcpRange, NoPorts, "enabled (TCP)"
	case "udp":
		return NoPorts, udpRange, "enabled (UDP)"
	default:
		return NoPorts, NoPorts, "disabled"
	}
}

// GameFilterRanges возвращает настроенные диапазоны портов TCP и UDP
// независимо от режима Game Filter (по умолчанию 1024-65535).
func (l Layout) GameFilterRanges() (tcp, udp string) {
	tcp, udp, _ = l.gameFilterSettings()
	return tcp, udp
}

// gameFilterSettings читает режим и диапазоны портов из
// utils\game_filter.enabled: некорректный диапазон заменяется стандартным,
// неизвестный режим — «выключено».
func (l Layout) gameFilterSettings() (tcpRange, udpRange, mode string) {
	raw, err := os.ReadFile(filepath.Join(l.Utils, "game_filter.enabled"))
	if err != nil {
		return FullPortRange, FullPortRange, "disabled"
	}
	text := strings.TrimPrefix(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\ufeff")
	tcpRange, udpRange, mode = FullPortRange, FullPortRange, ""
	if l.IsV2() {
		for _, line := range strings.Split(text, "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
			if !ok {
				continue
			}
			k, v = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
			switch k {
			case "mode":
				mode = strings.ToLower(v)
			case "all":
				mode = "all"
			case "tcp":
				if v == "" {
					mode = "tcp"
				} else if valid, err := ValidatePortRanges(v); err == nil {
					tcpRange = valid
				}
			case "udp":
				if v == "" {
					mode = "udp"
				} else if valid, err := ValidatePortRanges(v); err == nil {
					udpRange = valid
				}
			}
		}
		// Совместимость с файлом старого формата, оставшимся после обновления.
		if mode == "" {
			mode = strings.ToLower(strings.TrimSpace(strings.SplitN(text, "\n", 2)[0]))
		}
	} else {
		mode = strings.ToLower(strings.TrimSpace(strings.SplitN(text, "\n", 2)[0]))
	}
	switch mode {
	case "all", "tcp", "udp":
	default:
		mode = "disabled"
	}
	return tcpRange, udpRange, mode
}

// ValidatePortRanges проверяет список портов и диапазонов через запятую —
// как :validate_game_filter_range в service.bat: «1024-1934,1936-65535»,
// без ведущих нулей, порт не больше 65535, начало не больше конца. Пробелы
// игнорируются. Возвращает список без пробелов.
func ValidatePortRanges(s string) (string, error) {
	s = strings.ReplaceAll(strings.TrimSpace(s), " ", "")
	if s == "" {
		return "", errors.New("пустой список портов")
	}
	portNumber := func(p string) (int, bool) {
		if len(p) == 0 || len(p) > 5 || p[0] < '1' || p[0] > '9' {
			return 0, false
		}
		n := 0
		for _, c := range p {
			if c < '0' || c > '9' {
				return 0, false
			}
			n = n*10 + int(c-'0')
		}
		return n, n <= 65535
	}
	for _, item := range strings.Split(s, ",") {
		start, end, ranged := strings.Cut(item, "-")
		if !ranged {
			end = start
		}
		from, okFrom := portNumber(start)
		to, okTo := portNumber(end)
		if !okFrom || !okTo || from > to {
			return "", fmt.Errorf("недопустимый порт или диапазон %q (пример: 1024-1934,1936-65535)", item)
		}
	}
	return s, nil
}

// SetGameFilter переключает режим Game Filter: off удаляет файл-флаг,
// all/tcp/udp записывают его — как :game_switch в service.bat. Заданные
// диапазоны портов сохраняются. После смены режима запущенный winws.exe
// нужно перезапустить.
func (l Layout) SetGameFilter(mode string) error {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "off", "none", "disable", "0":
		if err := os.Remove(filepath.Join(l.Utils, "game_filter.enabled")); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	case "all", "tcp", "udp":
		tcp, udp, _ := l.gameFilterSettings()
		return l.writeGameFilter(strings.ToLower(strings.TrimSpace(mode)), tcp, udp)
	default:
		return fmt.Errorf("неизвестный режим Game Filter %q (допустимо: off, all, tcp, udp)", mode)
	}
}

// SetGameFilterPorts задаёт диапазоны портов TCP и UDP для Game Filter
// («1024-1934,1936-65535»), не меняя режим, — как :change_game_filter_range.
// Диапазоны поддерживаются только сборкой 2.x.
func (l Layout) SetGameFilterPorts(tcp, udp string) error {
	if !l.IsV2() {
		return errors.New("диапазоны портов Game Filter поддерживаются только в zapret 2.x")
	}
	tcp, err := ValidatePortRanges(tcp)
	if err != nil {
		return fmt.Errorf("TCP: %w", err)
	}
	udp, err = ValidatePortRanges(udp)
	if err != nil {
		return fmt.Errorf("UDP: %w", err)
	}
	_, _, mode := l.gameFilterSettings()
	return l.writeGameFilter(mode, tcp, udp)
}

// writeGameFilter сохраняет режим и диапазоны портов: в 2.x — три строки
// «mode=…», «tcp=…», «udp=…» (:save_game_filter_settings), в 1.x — режим
// одной строкой.
func (l Layout) writeGameFilter(mode, tcp, udp string) error {
	content := mode + "\r\n"
	if l.IsV2() {
		content = fmt.Sprintf("mode=%s\r\ntcp=%s\r\nudp=%s\r\n", mode, tcp, udp)
	}
	return os.WriteFile(filepath.Join(l.Utils, "game_filter.enabled"), []byte(content), 0o644)
}

// MigrateGameFilter приводит game_filter.enabled к формату установленной
// сборки: 2.x ждёт «mode=all», 1.x — просто «all» (она читает первую строку
// целиком и «mode=all» не понимает). Вызывается после автообновления и после
// отката, чтобы включённый режим не терялся при смене формата.
func (l Layout) MigrateGameFilter() error {
	path := filepath.Join(l.Utils, "game_filter.enabled")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	text := strings.TrimPrefix(strings.ReplaceAll(string(data), "\r\n", "\n"), "\ufeff")
	first, rest, hasRest := strings.Cut(text, "\n")
	v2 := l.IsV2()
	mode := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(first)), "mode=")
	if mode != "all" && mode != "tcp" && mode != "udp" {
		return nil
	}
	want := mode
	if v2 {
		want = "mode=" + mode
	}
	if first == want {
		return nil
	}
	// Остальные строки (диапазоны портов 2.x) сохраняем.
	out := want + "\r\n"
	if hasRest {
		out += strings.ReplaceAll(rest, "\n", "\r\n")
	}
	return os.WriteFile(path, []byte(out), 0o644)
}

// StrategyVars возвращает значения плейсхолдеров general*.bat для этой
// установки: пути и текущие режимы Game Filter и YouTube WS.
func (l Layout) StrategyVars() strategy.Vars {
	tcp, udp, _ := l.GameFilter()
	sep := string(filepath.Separator)
	ytOptions, ytProfile := l.YouTubeWS()
	return strategy.Vars{
		Bin:              l.Bin + sep,
		Lists:            l.Lists + sep,
		Lua:              filepath.Join(l.Root, "lua") + sep,
		GameTCP:          tcp,
		GameUDP:          udp,
		YoutubeWSOptions: ytOptions,
		YoutubeWSProfile: ytProfile,
	}
}

// YouTubeWSModes — режимы YouTube WS в порядке меню service.bat.
var YouTubeWSModes = []string{"disabled", "ws-fake", "ws-disorder", "ws-disorder2"}

// YouTubeWSMode возвращает текущий режим YouTube WS из
// utils\youtube_ws.enabled; без файла — ws-disorder, как в service.bat.
// В сборке 1.x режима нет — "".
func (l Layout) YouTubeWSMode() string {
	if !l.IsV2() {
		return ""
	}
	mode := "ws-disorder"
	if data, err := os.ReadFile(filepath.Join(l.Utils, "youtube_ws.enabled")); err == nil {
		mode = "disabled"
		for _, line := range strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
			line = strings.TrimSpace(line)
			if len(line) > 5 && strings.EqualFold(line[:5], "mode=") {
				mode = strings.ToLower(strings.TrimSpace(line[5:]))
				break
			}
		}
	}
	return mode
}

// SetYouTubeWS записывает режим YouTube WS — как :youtube_ws_switch. После
// смены запущенный winws.exe нужно перезапустить (или переустановить службу).
func (l Layout) SetYouTubeWS(mode string) error {
	if !l.IsV2() {
		return errors.New("YouTube WS есть только в zapret 2.x")
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	if !slices.Contains(YouTubeWSModes, mode) {
		return fmt.Errorf("неизвестный режим YouTube WS %q (допустимо: %s)", mode, strings.Join(YouTubeWSModes, ", "))
	}
	return os.WriteFile(filepath.Join(l.Utils, "youtube_ws.enabled"), []byte("mode="+mode+"\r\n"), 0o644)
}

// YouTubeWS возвращает значения переменных %YoutubeWSOptions% и
// %YoutubeWSProfile% из service.bat 2.x по файлу utils\youtube_ws.enabled.
func (l Layout) YouTubeWS() (options, profile string) {
	mode := l.YouTubeWSMode()
	var actions, extra string
	switch mode {
	case "ws-fake":
		actions = `--lua-desync=fake:blob=gz:tcp_seq=-10000:tcp_ack=-66000:ip_id=zero:repeats=5 --lua-desync=multidisorder:pos=1,midsld:ip_id=zero`
		extra = `--blob=gz:0x00000000`
	case "ws-disorder":
		actions = `--lua-desync=multidisorder:pos=1,midsld-1:ip_id=zero`
	case "ws-disorder2":
		actions = `--lua-desync=multidisorder:pos=1,sld+2,midsld+2,endhost-3:ip_id=zero`
	default:
		return "", ""
	}
	// Пути к Lua-файлам — абсолютные, а не ..\lua\ как в service.bat: у службы
	// рабочим каталогом не bin, и относительный путь она не найдёт.
	options = fmt.Sprintf(`--wf-tcp-empty=1 --ipcache-hostname=1 --lua-init=@"%s" --lua-init=@"%s"`,
		filepath.Join(l.Root, "lua", "wssize-compensate.lua"), filepath.Join(l.Root, "lua", "wssize-retry.lua"))
	if extra != "" {
		options += " " + extra
	}
	profile = `--name=GooglevideoWS --filter-tcp=443 --hostlist-domains=googlevideo.com --payload=all --in-range=-s1 --lua-desync=wssize_first_retry --lua-desync=wssize_compensate --in-range=x --lua-desync=wssize:wsize=1:scale=1 --payload=tls_client_hello ` + actions + ` --new`
	return options, profile
}

// IpsetStatus повторяет :ipset_switch_status из service.bat:
// any — фильтр пропускает все адреса (файл пуст), none — заглушка
// IpsetNoneMarker, loaded — загруженный список.
func (l Layout) IpsetStatus() string {
	data, err := os.ReadFile(filepath.Join(l.Lists, "ipset-all.txt"))
	if err != nil || len(bytes.TrimSpace(data)) == 0 {
		return "any"
	}
	if strings.Contains(string(data), IpsetNoneMarker) {
		return "none"
	}
	return "loaded"
}

// CycleIpset переключает IPSet Filter по кругу loaded → none → any → loaded
// и возвращает новый статус. Состояние хранится в filesystem, как в
// :ipset_switch: список в режиме none лежит в ipset-all.txt.backup.
func (l Layout) CycleIpset() (string, error) {
	listFile := filepath.Join(l.Lists, "ipset-all.txt")
	backupFile := listFile + ".backup"
	switch l.IpsetStatus() {
	case "loaded":
		if err := os.Remove(backupFile); err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if err := os.Rename(listFile, backupFile); err != nil {
			return "", err
		}
		if err := os.WriteFile(listFile, []byte(IpsetNoneMarker+"\r\n"), 0o644); err != nil {
			return "", err
		}
		return "none", nil
	case "none":
		if err := os.WriteFile(listFile, nil, 0o644); err != nil {
			return "", err
		}
		return "any", nil
	default:
		if _, err := os.Stat(backupFile); err != nil {
			return "", errors.New("нет резервной копии ipset-all.txt.backup — сначала обновите список (zapretctl update-ipset)")
		}
		if err := os.Remove(listFile); err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if err := os.Rename(backupFile, listFile); err != nil {
			return "", err
		}
		return "loaded", nil
	}
}

// EnsureUserLists создаёт пользовательские списки, если их ещё нет, — те же
// файлы и содержимое, что :load_user_lists в service.bat. В релизе их нет, а
// стратегии на них ссылаются: без них движок не стартует.
func (l Layout) EnsureUserLists() error {
	for _, u := range []struct{ file, content string }{
		{"ipset-exclude-user.txt", IpsetNoneMarker + "\r\n"},
		{"list-general-user.txt", "# Never leave this file empty\r\ndomain.example.abc\r\n"},
		{"list-exclude-user.txt", "domain.example.abc\r\n"},
	} {
		path := filepath.Join(l.Lists, u.file)
		if _, err := os.Stat(path); err == nil {
			continue
		}
		if err := os.MkdirAll(l.Lists, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(u.content), 0o644); err != nil {
			return fmt.Errorf("создание %s: %w", u.file, err)
		}
	}
	return nil
}

// AutoUpdateCheckEnabled сообщает, есть ли флаг utils\check_updates.enabled.
func (l Layout) AutoUpdateCheckEnabled() bool {
	_, err := os.Stat(filepath.Join(l.Utils, "check_updates.enabled"))
	return err == nil
}

// ToggleAutoUpdateCheck включает/выключает проверку обновлений при запуске и
// возвращает новое состояние — как :check_updates_switch в service.bat.
func (l Layout) ToggleAutoUpdateCheck() (bool, error) {
	flagFile := filepath.Join(l.Utils, "check_updates.enabled")
	if _, err := os.Stat(flagFile); err == nil {
		if err := os.Remove(flagFile); err != nil {
			return false, err
		}
		return false, nil
	}
	if err := os.WriteFile(flagFile, []byte("ENABLED\r\n"), 0o644); err != nil {
		return false, err
	}
	return true, nil
}
