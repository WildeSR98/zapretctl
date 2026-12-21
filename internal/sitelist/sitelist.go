// Package sitelist проверяет доступность сайтов и, если сайт не открывается,
// автоматически добавляет его домен в пользовательский hostlist, а IP-адреса —
// в ipset. Добавленные IP дублируются в ipset-auto-user.txt, чтобы
// восстановиться после обновления ipset-all.txt из репозитория.
package sitelist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/net/idna"

	"zapretctl/internal/zapret"
)

const (
	// UserHostListFile — hostlist, на который ссылаются general*.bat.
	UserHostListFile = "list-general-user.txt"
	// AutoIpsetFile — сохранённые IP-адреса авто-добавленных сайтов.
	AutoIpsetFile = "ipset-auto-user.txt"
	// AutoSitesFile — журнал авто-добавлений для отката.
	AutoSitesFile = "auto-sites.json"
)

// ProbeResult — итог проверки загрузки сайта.
type ProbeResult struct {
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// Options настраивает Check; Probe и LookupIP можно подменить в тестах.
type Options struct {
	Timeout  time.Duration
	Add      bool
	Probe    func(ctx context.Context, host string) ProbeResult
	LookupIP func(ctx context.Context, host string) ([]net.IP, error)
}

// DefaultOptions возвращает настройки с реальной HTTP-проверкой и DNS.
func DefaultOptions(timeout time.Duration, add bool) Options {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return Options{
		Timeout: timeout,
		Add:     add,
		Probe: func(ctx context.Context, host string) ProbeResult {
			return ProbeHTTP(ctx, host, timeout)
		},
		LookupIP: defaultLookupIP,
	}
}

// Report — результат обработки одного адреса.
type Report struct {
	Input             string   `json:"input"`
	Host              string   `json:"host"`
	Reachable         bool     `json:"reachable"`
	Probe             string   `json:"probe"`
	Excluded          bool     `json:"excluded,omitempty"`
	AlreadyInHostList bool     `json:"alreadyInHostList,omitempty"`
	AddedHost         bool     `json:"addedHost,omitempty"`
	AddedHosts        []string `json:"addedHosts,omitempty"`
	ResolvedIPs       []string `json:"resolvedIPs,omitempty"`
	AddedIPs          []string `json:"addedIPs,omitempty"`
	Message           string   `json:"message"`
	Error             string   `json:"error,omitempty"`
}

// AutoRecord — запись журнала авто-добавлений (для отката).
type AutoRecord struct {
	Input   string   `json:"input"`
	Host    string   `json:"host"`
	AddedAt string   `json:"addedAt"`
	Hosts   []string `json:"hosts,omitempty"`
	IPs     []string `json:"ips,omitempty"` // CIDR, сохранённые в ipset-auto-user.txt
}

// Check проверяет адреса по очереди. Если сайт не загружается и Add=true,
// дописывает домен в list-general-user.txt, а его IP — в ipset-all.txt и
// ipset-auto-user.txt. Уже присутствующие записи и исключения не трогаются.
func Check(ctx context.Context, layout zapret.Layout, inputs []string, opt Options) ([]Report, error) {
	if opt.Timeout <= 0 {
		opt.Timeout = 10 * time.Second
	}
	if opt.Probe == nil {
		opt.Probe = func(ctx context.Context, host string) ProbeResult {
			return ProbeHTTP(ctx, host, opt.Timeout)
		}
	}
	if opt.LookupIP == nil {
		opt.LookupIP = defaultLookupIP
	}

	var reports []Report
	for _, input := range inputs {
		if err := ctx.Err(); err != nil {
			return reports, err
		}
		r := Report{Input: input}
		host, err := NormalizeHost(input)
		if err != nil {
			r.Message = err.Error()
			reports = append(reports, r)
			continue
		}
		r.Host = host
		pr := opt.Probe(ctx, host)
		r.Reachable, r.Probe = pr.OK, pr.Detail
		if err := ctx.Err(); err != nil {
			return reports, err
		}
		if pr.OK {
			r.Message = "сайт загружается — списки не изменены"
			reports = append(reports, r)
			continue
		}
		if !opt.Add {
			r.Message = "сайт не загружается; добавление выключено"
			reports = append(reports, r)
			continue
		}

		isIP := net.ParseIP(host) != nil
		if !isIP && hostExcluded(layout, host) {
			r.Excluded = true
			r.Message = "домен находится в списке исключений — не добавляю"
			reports = append(reports, r)
			continue
		}
		if !isIP && hostInAnyList(layout, host) {
			r.AlreadyInHostList = true
			r.Message = "домен уже есть в hostlist — списки не меняю; причина, вероятно, в стратегии"
			reports = append(reports, r)
			continue
		}

		var parts []string
		var record AutoRecord
		record.Input, record.Host = input, host
		if !isIP {
			var addable []string
			for _, c := range HostCandidates(host) {
				if hostExcluded(layout, c) || hostInAnyList(layout, c) {
					continue
				}
				addable = append(addable, c)
			}
			added, err := AppendUniqueLines(filepath.Join(layout.Lists, UserHostListFile), addable)
			if err != nil {
				r.Error = err.Error()
				parts = append(parts, "не удалось записать hostlist: "+err.Error())
			} else if len(added) > 0 {
				r.AddedHost = true
				r.AddedHosts = added
				record.Hosts = added
				parts = append(parts, "домен добавлен в "+UserHostListFile+": "+strings.Join(added, ", "))
			} else {
				r.AlreadyInHostList = true
				parts = append(parts, "домен уже есть в hostlist")
			}
		}

		var ips []net.IP
		if isIP {
			ips = []net.IP{net.ParseIP(host)}
		} else {
			ips, err = opt.LookupIP(ctx, host)
			if err != nil {
				parts = append(parts, "не удалось получить IP: "+short(err.Error()))
			}
		}
		if err := ctx.Err(); err != nil {
			return reports, err
		}

		ipsetPath := filepath.Join(layout.Lists, "ipset-all.txt")
		autoPath := filepath.Join(layout.Lists, AutoIpsetFile)
		excludedIPs := 0
		var persistedIPs []string
		for _, ip := range ips {
			if ip == nil {
				continue
			}
			cidr := CidrForIP(ip)
			r.ResolvedIPs = append(r.ResolvedIPs, cidr)
			if IsJunkIP(ip) || IPExcluded(layout, ip) {
				excludedIPs++
				continue
			}
			if _, err := AppendUniqueLines(autoPath, []string{cidr}); err != nil {
				r.Error = err.Error()
				parts = append(parts, "не удалось записать "+AutoIpsetFile+": "+err.Error())
				continue
			}
			persistedIPs = append(persistedIPs, cidr)
			current, readErr := os.ReadFile(ipsetPath)
			if readErr != nil && !os.IsNotExist(readErr) {
				r.Error = readErr.Error()
				parts = append(parts, "не удалось прочитать ipset-all.txt: "+readErr.Error())
				continue
			}
			if IPInIpset(current, ip) {
				continue
			}
			added, err := AppendUniqueLines(ipsetPath, []string{cidr})
			if err != nil {
				r.Error = err.Error()
				parts = append(parts, "не удалось записать ipset-all.txt: "+err.Error())
				continue
			}
			if len(added) > 0 {
				r.AddedIPs = append(r.AddedIPs, cidr)
			}
		}
		if len(persistedIPs) > 0 {
			record.IPs = persistedIPs
		}
		if len(ips) > 0 && excludedIPs == len(ips) && !r.AddedHost && len(r.AddedIPs) == 0 {
			r.Excluded = true
		}
		if len(r.AddedIPs) > 0 {
			parts = append(parts, "IP добавлены в ipset-all.txt: "+strings.Join(r.AddedIPs, ", "))
		} else if len(r.ResolvedIPs) > 0 && excludedIPs < len(r.ResolvedIPs) {
			parts = append(parts, "IP уже покрыты ipset")
		}
		if excludedIPs > 0 && len(r.AddedIPs) == 0 && !r.AddedHost {
			parts = append(parts, "IP в списке исключений ipset")
		}
		if len(record.Hosts) > 0 || len(record.IPs) > 0 {
			record.AddedAt = time.Now().Format(time.RFC3339)
			if err := addAutoRecord(layout, record); err != nil {
				r.Error = err.Error()
				parts = append(parts, "не удалось обновить журнал авто-добавлений: "+err.Error())
			}
		}
		r.Message = strings.Join(parts, "; ")
		if r.Message == "" {
			r.Message = "изменений нет"
		}
		reports = append(reports, r)
	}
	return reports, nil
}

// NormalizeHost превращает URL или домен в нижний регистр ASCII-домена.
// Принимает "https://Example.com/path", "example.com:8443", "sub.example.com"
// и IP-адреса. Для доменов допускается Unicode (IDN → punycode).
func NormalizeHost(input string) (string, error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return "", errors.New("пустой адрес")
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("некорректный адрес %q: %w", input, err)
	}
	host := u.Hostname()
	if host == "" {
		return "", fmt.Errorf("не удалось выделить домен из %q", input)
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if ip := net.ParseIP(host); ip != nil {
		return host, nil
	}
	ascii, err := idna.Lookup.ToASCII(host)
	if err != nil {
		return "", fmt.Errorf("некорректный домен %q: %w", host, err)
	}
	ascii = strings.ToLower(ascii)
	if len(ascii) == 0 || len(ascii) > 253 || !strings.Contains(ascii, ".") {
		return "", fmt.Errorf("некорректный домен %q", ascii)
	}
	for _, label := range strings.Split(ascii, ".") {
		if label == "" || len(label) > 63 {
			return "", fmt.Errorf("некорректный домен %q", ascii)
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
				return "", fmt.Errorf("некорректный домен %q", ascii)
			}
		}
	}
	return ascii, nil
}

// ProbeHTTP проверяет загрузку https://<host>/ с прямым соединением (без
// системного прокси). Любой HTTP-ответ означает, что сайт доступен.
func ProbeHTTP(ctx context.Context, host string, timeout time.Duration) ProbeResult {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: timeout}).DialContext,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		ForceAttemptHTTP2:     true,
		DisableKeepAlives:     true,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr}
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, "https://"+host+"/", nil)
	if err != nil {
		return ProbeResult{Detail: short(err.Error())}
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) zapretctl/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return ProbeResult{Detail: short(err.Error())}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))
	return ProbeResult{OK: true, Detail: fmt.Sprintf("HTTP %d", resp.StatusCode)}
}

func defaultLookupIP(ctx context.Context, host string) ([]net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, a.IP)
	}
	return out, nil
}

// CidrForIP возвращает /32 для IPv4 и /128 для IPv6.
func CidrForIP(ip net.IP) string {
	if v4 := ip.To4(); v4 != nil {
		return v4.String() + "/32"
	}
	return ip.String() + "/128"
}

// HostInList проверяет, есть ли домен в содержимом hostlist-файла.
func HostInList(data []byte, host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	for _, ln := range strings.Split(string(data), "\n") {
		ln = strings.TrimSpace(strings.TrimSuffix(ln, "\r"))
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		if i := strings.IndexAny(ln, "# \t"); i >= 0 {
			ln = ln[:i]
		}
		if strings.ToLower(strings.TrimSuffix(ln, ".")) == host {
			return true
		}
	}
	return false
}

// IPInIpset проверяет, покрыт ли ip каким-либо CIDR/адресом из ipset-файла.
func IPInIpset(data []byte, ip net.IP) bool {
	for _, ln := range strings.Split(string(data), "\n") {
		ln = strings.TrimSpace(strings.TrimSuffix(ln, "\r"))
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		token := ln
		if i := strings.IndexAny(token, "# \t"); i >= 0 {
			token = token[:i]
		}
		if strings.Contains(token, "/") {
			_, network, err := net.ParseCIDR(token)
			if err == nil && network.Contains(ip) {
				return true
			}
			continue
		}
		if p := net.ParseIP(token); p != nil && p.Equal(ip) {
			return true
		}
	}
	return false
}

// IPExcluded проверяет ip по ipset-exclude.txt и ipset-exclude-user.txt.
func IPExcluded(layout zapret.Layout, ip net.IP) bool {
	for _, name := range []string{"ipset-exclude.txt", "ipset-exclude-user.txt"} {
		data, err := os.ReadFile(filepath.Join(layout.Lists, name))
		if err == nil && IPInIpset(data, ip) {
			return true
		}
	}
	return false
}

func hostExcluded(layout zapret.Layout, host string) bool {
	for _, name := range []string{"list-exclude.txt", "list-exclude-user.txt"} {
		data, err := os.ReadFile(filepath.Join(layout.Lists, name))
		if err == nil && HostInList(data, host) {
			return true
		}
	}
	return false
}

func hostInAnyList(layout zapret.Layout, host string) bool {
	for _, name := range []string{"list-general.txt", "list-general-user.txt", "list-google.txt"} {
		data, err := os.ReadFile(filepath.Join(layout.Lists, name))
		if err == nil && HostInList(data, host) {
			return true
		}
	}
	return false
}

// AppendUniqueLines дописывает в файл только отсутствующие строки (без учёта
// регистра), сохраняя остальное содержимое. Запись атомарная: временный файл
// в том же каталоге + переименование. Возвращает реально добавленные строки.
func AppendUniqueLines(path string, lines []string) ([]string, error) {
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	seen := make(map[string]bool)
	for _, ln := range strings.Split(string(existing), "\n") {
		key := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(ln, "\r")))
		if key != "" && !strings.HasPrefix(key, "#") {
			seen[key] = true
		}
	}
	var add []string
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		key := strings.ToLower(ln)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		add = append(add, ln)
	}
	if len(add) == 0 {
		return nil, nil
	}
	var b strings.Builder
	b.Write(existing)
	if len(existing) > 0 && !strings.HasSuffix(string(existing), "\n") {
		b.WriteString("\r\n")
	}
	for _, ln := range add {
		b.WriteString(ln + "\r\n")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, ".zapretctl-list-*.tmp")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	if _, err := tmp.WriteString(b.String()); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return nil, err
	}
	_ = os.Chmod(tmpName, 0o644)
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return nil, err
	}
	return add, nil
}

// ReapplyAutoIPs заново добавляет в ipset-all.txt IP из ipset-auto-user.txt,
// которых там нет (например, после обновления списка из репозитория).
// Возвращает количество добавленных строк.
func ReapplyAutoIPs(layout zapret.Layout) (int, error) {
	autoData, err := os.ReadFile(filepath.Join(layout.Lists, AutoIpsetFile))
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	ipsetPath := filepath.Join(layout.Lists, "ipset-all.txt")
	current, err := os.ReadFile(ipsetPath)
	if err != nil && !os.IsNotExist(err) {
		return 0, err
	}
	var need []string
	for _, ln := range strings.Split(string(autoData), "\n") {
		ln = strings.TrimSpace(strings.TrimSuffix(ln, "\r"))
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		var ip net.IP
		if strings.Contains(ln, "/") {
			_, network, perr := net.ParseCIDR(ln)
			if perr != nil {
				continue
			}
			ip = network.IP
			ln = CidrForIP(ip)
		} else {
			ip = net.ParseIP(ln)
			if ip == nil {
				continue
			}
			ln = CidrForIP(ip)
		}
		if !IPInIpset(current, ip) {
			need = append(need, ln)
		}
	}
	added, err := AppendUniqueLines(ipsetPath, need)
	return len(added), err
}

// HostCandidates возвращает введённый домен и, если уместно, парный
// www./apex-вариант: example.com ↔ www.example.com.
func HostCandidates(host string) []string {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if host == "" {
		return nil
	}
	out := []string{host}
	labels := strings.Split(host, ".")
	switch {
	case strings.HasPrefix(host, "www.") && len(labels) >= 3:
		out = append(out, strings.TrimPrefix(host, "www."))
	case len(labels) == 2:
		out = append(out, "www."+host)
	}
	return out
}

// IsJunkIP отбрасывает адреса, которые не имеет смысла добавлять в ipset.
func IsJunkIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.IsUnspecified() || v4.IsLoopback() || v4.IsMulticast() ||
			v4.IsLinkLocalUnicast() || v4.IsPrivate() || v4.Equal(net.IPv4bcast)
	}
	return ip.IsUnspecified() || ip.IsLoopback() || ip.IsMulticast() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsPrivate()
}

// History возвращает журнал авто-добавлений.
func History(layout zapret.Layout) ([]AutoRecord, error) {
	return loadAutoRecords(layout)
}

func loadAutoRecords(layout zapret.Layout) ([]AutoRecord, error) {
	data, err := os.ReadFile(filepath.Join(layout.Lists, AutoSitesFile))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	var recs []AutoRecord
	if err := json.Unmarshal(data, &recs); err != nil {
		return nil, fmt.Errorf("разбор %s: %w", AutoSitesFile, err)
	}
	return recs, nil
}

func saveAutoRecords(layout zapret.Layout, recs []AutoRecord) error {
	data, err := json.MarshalIndent(recs, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(layout.Lists, AutoSitesFile), data)
}

func addAutoRecord(layout zapret.Layout, rec AutoRecord) error {
	recs, err := loadAutoRecords(layout)
	if err != nil {
		return err
	}
	for i := range recs {
		if strings.EqualFold(recs[i].Host, rec.Host) {
			recs[i].Input = rec.Input
			recs[i].AddedAt = rec.AddedAt
			recs[i].Hosts = unionStrings(recs[i].Hosts, rec.Hosts)
			recs[i].IPs = unionStrings(recs[i].IPs, rec.IPs)
			return saveAutoRecords(layout, recs)
		}
	}
	return saveAutoRecords(layout, append(recs, rec))
}

func unionStrings(a, b []string) []string {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, s := range append(append([]string{}, a...), b...) {
		k := strings.ToLower(s)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, s)
	}
	return out
}

// RemoveAuto откатывает одно авто-добавление: удаляет добавленные им домены
// из list-general-user.txt и его IP из ipset-all.txt/ipset-auto-user.txt,
// если эти IP не нужны другим записям журнала.
func RemoveAuto(layout zapret.Layout, host string) ([]string, error) {
	key := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h, err := NormalizeHost(host); err == nil {
		key = h
	}
	recs, err := loadAutoRecords(layout)
	if err != nil {
		return nil, err
	}
	var target *AutoRecord
	var kept []AutoRecord
	for _, rec := range recs {
		if strings.EqualFold(rec.Host, key) {
			c := rec
			target = &c
			continue
		}
		kept = append(kept, rec)
	}
	if target == nil {
		return nil, fmt.Errorf("в журнале авто-добавлений нет %q", key)
	}
	usedIPs := map[string]bool{}
	usedHosts := map[string]bool{}
	for _, rec := range kept {
		for _, h := range rec.Hosts {
			usedHosts[strings.ToLower(h)] = true
		}
		for _, ip := range rec.IPs {
			usedIPs[strings.ToLower(ip)] = true
		}
	}
	var removed []string
	var hosts []string
	for _, h := range target.Hosts {
		if !usedHosts[strings.ToLower(h)] {
			hosts = append(hosts, h)
		}
	}
	if len(hosts) > 0 {
		n, err := RemoveExactLines(filepath.Join(layout.Lists, UserHostListFile), hosts)
		if err != nil {
			return removed, err
		}
		if n > 0 {
			removed = append(removed, fmt.Sprintf("доменов удалено из %s: %d", UserHostListFile, n))
		}
	}
	var ips []string
	for _, ip := range target.IPs {
		if !usedIPs[strings.ToLower(ip)] {
			ips = append(ips, ip)
		}
	}
	if len(ips) > 0 {
		if n, err := RemoveExactLines(filepath.Join(layout.Lists, "ipset-all.txt"), ips); err != nil {
			return removed, err
		} else if n > 0 {
			removed = append(removed, fmt.Sprintf("IP удалено из ipset-all.txt: %d", n))
		}
		if n, err := RemoveExactLines(filepath.Join(layout.Lists, AutoIpsetFile), ips); err != nil {
			return removed, err
		} else if n > 0 {
			removed = append(removed, fmt.Sprintf("IP удалено из %s: %d", AutoIpsetFile, n))
		}
	}
	if err := saveAutoRecords(layout, kept); err != nil {
		return removed, err
	}
	return removed, nil
}

// RemoveExactLines удаляет строки, точно совпадающие (без учёта регистра и
// пробелов по краям) с одной из lines. Возвращает число удалённых строк.
func RemoveExactLines(path string, lines []string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	want := make(map[string]bool, len(lines))
	for _, l := range lines {
		want[strings.ToLower(strings.TrimSpace(l))] = true
	}
	raw := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	kept := make([]string, 0, len(raw))
	removed := 0
	for _, ln := range raw {
		key := strings.ToLower(strings.TrimSpace(ln))
		if key != "" && want[key] {
			removed++
			continue
		}
		kept = append(kept, ln)
	}
	if removed == 0 {
		return 0, nil
	}
	out := strings.Join(kept, "\r\n")
	if err := writeAtomic(path, []byte(out)); err != nil {
		return 0, err
	}
	return removed, nil
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".zapretctl-list-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	_ = os.Chmod(name, 0o644)
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

func short(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > 160 {
		return string(r[:160]) + "…"
	}
	return s
}
