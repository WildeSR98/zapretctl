// Package diag — неразрушающая диагностика по мотивам Run Diagnostics из
// service.bat: проверяет службы, конфликтующие программы, hosts, DNS и т.п.
// В отличие от оригинала ничего не удаляет и не «лечит» автоматически.
package diag

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"zapretctl/internal/update"
	"zapretctl/internal/winproc"
	"zapretctl/internal/winservice"
	"zapretctl/internal/winws"
	"zapretctl/internal/zapret"
)

// Check — один результат диагностики. Status: ok, warn, fail.
type Check struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
	Link   string `json:"link,omitempty"`
	Action string `json:"action,omitempty"`
}

// Run выполняет все проверки. Требует только чтения; администратор нужен
// разве что для более полного вывода sc query.
func Run(layout zapret.Layout) []Check {
	var out []Check
	add := func(id, title, status, detail, link string) {
		out = append(out, Check{ID: id, Title: title, Status: status, Detail: detail, Link: link})
	}

	if winservice.IsElevated() {
		add("admin", "Права администратора", "ok", "процесс запущен с повышенными правами", "")
	} else {
		add("admin", "Права администратора", "warn", "без администратора недоступны установка службы, тесты и изменение hosts", "")
	}

	if st, installed, err := winservice.Query("BFE"); err == nil && installed && strings.EqualFold(st, "RUNNING") {
		add("bfe", "Base Filtering Engine", "ok", "служба BFE запущена", "")
	} else {
		add("bfe", "Base Filtering Engine", "fail", "служба BFE не запущена — она необходима для работы zapret", "")
	}

	if enabled, server := systemProxy(); enabled {
		add("proxy", "Системный прокси", "warn", "включён системный прокси: "+server+". Убедитесь, что он не мешает Discord/YouTube", "")
	} else {
		add("proxy", "Системный прокси", "ok", "системный прокси выключен", "")
	}

	// В service.bat timestamps включаются молча; здесь только предупреждение,
	// включает кнопка «Включить TCP timestamps».
	if enabled, err := tcpTimestampsEnabled(); err != nil {
		add("tcp-timestamps", "TCP timestamps", "warn", "не удалось проверить: "+err.Error(), "")
	} else if enabled {
		add("tcp-timestamps", "TCP timestamps", "ok", "TCP timestamps включены", "")
	} else {
		add("tcp-timestamps", "TCP timestamps", "warn", "TCP timestamps выключены — без них часть стратегий работает хуже", "")
		out[len(out)-1].Action = "enable-timestamps"
	}

	if processRunning("AdguardSvc.exe") {
		add("adguard", "Adguard", "fail", "процесс AdguardSvc.exe найден — может мешать Discord", "https://github.com/Flowseal/zapret-discord-youtube/issues/417")
	} else {
		add("adguard", "Adguard", "ok", "процесс не найден", "")
	}

	services := activeServices()
	if killer := matchingServices(services, func(n string) bool { return strings.Contains(n, "killer") }); len(killer) > 0 {
		add("killer", "Killer", "fail", "службы Killer конфликтуют с zapret: "+strings.Join(killer, ", "), "https://github.com/Flowseal/zapret-discord-youtube/issues/2512#issuecomment-2821119513")
	} else {
		add("killer", "Killer", "ok", "службы Killer не найдены", "")
	}

	if found := matchingServices(services, func(n string) bool {
		return strings.Contains(n, "intel") && strings.Contains(n, "connectivity") && strings.Contains(n, "network")
	}); len(found) > 0 {
		add("intel", "Intel Connectivity Network", "fail", "найдено: "+strings.Join(found, ", ")+" — конфликтует с zapret", "https://github.com/ValdikSS/GoodbyeDPI/issues/541#issuecomment-2661670982")
	} else {
		add("intel", "Intel Connectivity Network", "ok", "служба не найдена", "")
	}

	if found := matchingServices(services, func(n string) bool {
		return strings.Contains(n, "tracsrvwrapper") || strings.Contains(n, "epwd")
	}); len(found) > 0 {
		add("checkpoint", "Check Point", "fail", "службы Check Point найдены: "+strings.Join(found, ", ")+" — конфликтуют с zapret", "")
	} else {
		add("checkpoint", "Check Point", "ok", "службы не найдены", "")
	}

	if found := matchingServices(services, func(n string) bool { return strings.Contains(n, "smartbyte") }); len(found) > 0 {
		add("smartbyte", "SmartByte", "fail", "службы SmartByte найдены: "+strings.Join(found, ", ")+" — конфликтуют с zapret", "")
	} else {
		add("smartbyte", "SmartByte", "ok", "службы SmartByte не найдены", "")
	}

	if hasCyrillic(layout.Root) {
		add("cyrillic-path", "Кириллица в пути", "warn", "путь содержит кириллицу: "+layout.Root+". Если обход не работает, перенесите zapret в каталог без неё, например C:\\zapret", "")
	} else {
		add("cyrillic-path", "Кириллица в пути", "ok", "в пути нет кириллицы", "")
	}
	if oneDrive := os.Getenv("OneDrive"); oneDrive != "" && underDir(layout.Root, oneDrive) {
		add("onedrive", "OneDrive", "fail", "zapret лежит в папке OneDrive ("+oneDrive+"). Если обход не работает, перенесите его в другой каталог, например C:\\zapret", "")
	} else {
		add("onedrive", "OneDrive", "ok", "папка OneDrive не используется", "")
	}

	if sysFiles, _ := filepath.Glob(filepath.Join(layout.Bin, "*.sys")); len(sysFiles) == 0 {
		add("windivert-sys", "WinDivert64.sys", "fail", "в bin\\ не найден файл драйвера *.sys", "")
	} else {
		add("windivert-sys", "WinDivert64.sys", "ok", "драйвер на месте: "+filepath.Base(sysFiles[0]), "")
	}

	if vpn := matchingServices(services, func(n string) bool { return strings.Contains(n, "vpn") }); len(vpn) > 0 {
		add("vpn", "VPN-службы", "warn", "найдены активные VPN-службы: "+strings.Join(vpn, ", ")+". Некоторые VPN конфликтуют с zapret", "")
	} else {
		add("vpn", "VPN-службы", "ok", "активные VPN-службы не найдены", "")
	}

	if dohCount() > 0 {
		add("doh", "Secure DNS", "ok", "в Windows настроен DNS over HTTPS (найдено интерфейсов: "+fmt.Sprint(dohCount())+")", "")
	} else {
		add("doh", "Secure DNS", "warn", "в Windows не найден DoH. Включите Secure DNS в браузере или Windows 11", "")
	}

	if hostsHasYouTube() {
		add("hosts-youtube", "hosts и YouTube", "warn", "в hosts есть записи youtube.com или youtu.be — могут мешать доступу к YouTube", "")
	} else {
		add("hosts-youtube", "hosts и YouTube", "ok", "записей youtube.com/youtu.be в hosts нет", "")
	}

	winwsRunning := winws.Running()
	divertState, divertInstalled, _ := winservice.Query("WinDivert")
	if divertInstalled && strings.EqualFold(divertState, "RUNNING") && !winwsRunning {
		add("windivert-run", "WinDivert без winws.exe", "warn", "служба WinDivert активна, хотя winws.exe не запущен. Возможно, драйвер использует другая программа; можно удалить службу, если вы уверены", "")
		out[len(out)-1].Action = "delete-windivert"
	} else if winwsRunning {
		add("windivert-run", "WinDivert и winws.exe", "ok", "winws.exe запущен", "")
	} else {
		add("windivert-run", "WinDivert и winws.exe", "ok", "winws.exe не запущен, WinDivert не активен", "")
	}

	var conflicts []string
	for _, n := range []string{"goodbyedpi", "discordfix_zapret", "winws1", "winws2"} {
		if raw, ok := services[n]; ok {
			conflicts = append(conflicts, raw)
		}
	}
	if len(conflicts) > 0 {
		add("conflicts", "Другие обходы", "fail", "установлены конкурирующие службы: "+strings.Join(conflicts, ", ")+". Удалите их вручную", "")
		out[len(out)-1].Action = "remove-conflicts"
	} else {
		add("conflicts", "Другие обходы", "ok", "GoodbyeDPI/discordfix_zapret/winws1/winws2 не найдены", "")
	}
	if layout.Utils != "" {
		out = append(out, EngineLogChecks(layout)...)
	}
	return out
}

func systemProxy() (enabled bool, server string) {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return false, ""
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("ProxyEnable")
	if err != nil {
		return false, ""
	}
	if v == 0 {
		return false, ""
	}
	s, _, _ := k.GetStringValue("ProxyServer")
	if s == "" {
		s = "(адрес не указан)"
	}
	return true, s
}

func dohCount() int {
	const base = `SYSTEM\CurrentControlSet\Services\Dnscache\InterfaceSpecificParameters`
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, base, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return 0
	}
	defer k.Close()
	names, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return 0
	}
	count := 0
	for _, name := range names {
		sub, err := registry.OpenKey(registry.LOCAL_MACHINE, base+`\`+name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		flags, _, err := sub.GetIntegerValue("DohFlags")
		sub.Close()
		if err == nil && flags > 0 {
			count++
		}
	}
	return count
}

func hostsHasYouTube() bool {
	data, err := os.ReadFile(update.HostsPath())
	if err != nil {
		return false
	}
	low := strings.ToLower(string(data))
	return strings.Contains(low, "youtube.com") || strings.Contains(low, "youtu.be")
}

func processRunning(image string) bool {
	out, err := winproc.Hide(exec.Command("tasklist", "/FI", "IMAGENAME eq "+image, "/NH")).Output()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(out)), strings.ToLower(image))
}

// tcpTimestampsEnabled читает состояние TCP timestamps из сценария
// `netsh interface tcp dump`: его команды пишутся по-английски на любой
// Windows, в отличие от вывода `netsh … show global`.
func tcpTimestampsEnabled() (bool, error) {
	out, err := winproc.Hide(exec.Command("netsh", "interface", "tcp", "dump")).Output()
	if err != nil {
		return false, fmt.Errorf("netsh: %w", err)
	}
	_, rest, found := strings.Cut(strings.ToLower(string(out)), "timestamps=")
	if !found {
		return false, errors.New("в выводе netsh нет параметра timestamps")
	}
	value := strings.TrimRight(strings.SplitN(rest, " ", 2)[0], "\r\n")
	return value == "enabled", nil
}

// hasCyrillic сообщает, есть ли в пути русские буквы — как проверка
// «Cyrillic path» в service.bat.
func hasCyrillic(path string) bool {
	for _, r := range path {
		if (r >= 'а' && r <= 'я') || (r >= 'А' && r <= 'Я') || r == 'ё' || r == 'Ё' {
			return true
		}
	}
	return false
}

// underDir сообщает, что path лежит внутри dir (без учёта регистра).
func underDir(path, dir string) bool {
	normalize := func(p string) string {
		return strings.ToLower(strings.TrimRight(p, `\/`) + `\`)
	}
	return strings.HasPrefix(normalize(path), normalize(dir))
}

// activeServices возвращает имена активных (запущенных) служб и драйверов —
// тот же набор, что показывает `sc query`. Читается через SCM API, поэтому
// не зависит от языка Windows.
func activeServices() map[string]string {
	res := map[string]string{}
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_ENUMERATE_SERVICE|windows.SC_MANAGER_CONNECT)
	if err != nil {
		return res
	}
	defer windows.CloseServiceHandle(m)
	var bytesNeeded, returned uint32
	var buf []byte
	for {
		var p *byte
		if len(buf) > 0 {
			p = &buf[0]
		}
		err = windows.EnumServicesStatusEx(m, windows.SC_ENUM_PROCESS_INFO,
			windows.SERVICE_WIN32|windows.SERVICE_DRIVER, windows.SERVICE_ACTIVE,
			p, uint32(len(buf)), &bytesNeeded, &returned, nil, nil)
		if err == nil {
			break
		}
		if err != syscall.ERROR_MORE_DATA || bytesNeeded <= uint32(len(buf)) {
			return res
		}
		buf = make([]byte, bytesNeeded)
	}
	if returned == 0 {
		return res
	}
	entries := unsafe.Slice((*windows.ENUM_SERVICE_STATUS_PROCESS)(unsafe.Pointer(&buf[0])), int(returned))
	for _, e := range entries {
		name := windows.UTF16PtrToString(e.ServiceName)
		res[strings.ToLower(name)] = name
	}
	return res
}

func matchingServices(services map[string]string, match func(lowerName string) bool) []string {
	var out []string
	for low, raw := range services {
		if match(low) {
			out = append(out, raw)
		}
	}
	return out
}
