package sitelist

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"zapretctl/internal/zapret"
)

func testLayout(t *testing.T) zapret.Layout {
	t.Helper()
	root := t.TempDir()
	l := zapret.Layout{
		Root:  root,
		Bin:   filepath.Join(root, "bin"),
		Lists: filepath.Join(root, "lists"),
		Utils: filepath.Join(root, "utils"),
	}
	if err := os.MkdirAll(l.Lists, 0o755); err != nil {
		t.Fatal(err)
	}
	writeList(t, l, "list-general-user.txt", "# Never leave this file empty\r\ndomain.example.abc\r\n")
	writeList(t, l, "list-general.txt", "youtube.com\r\ndiscord.com\r\n")
	writeList(t, l, "list-google.txt", "google.com\r\n")
	writeList(t, l, "list-exclude.txt", "youtu.be\r\n")
	writeList(t, l, "ipset-exclude.txt", "127.0.0.0/8\r\n10.0.0.0/8\r\n")
	return l
}

func writeList(t *testing.T, l zapret.Layout, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(l.Lists, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readList(t *testing.T, l zapret.Layout, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(l.Lists, name))
	if err != nil {
		t.Fatalf("чтение %s: %v", name, err)
	}
	return string(data)
}

func TestNormalizeHost(t *testing.T) {
	ok := map[string]string{
		"https://Example.COM/path?x=1#f": "example.com",
		"example.com:8443":               "example.com",
		"sub.example.com.":               "sub.example.com",
		"http://user:pass@Example.com":   "example.com",
		"1.1.1.1":                        "1.1.1.1",
		"  https://youtu.be/abc  ":       "youtu.be",
	}
	for in, want := range ok {
		got, err := NormalizeHost(in)
		if err != nil || got != want {
			t.Errorf("NormalizeHost(%q) = %q, %v; ожидалось %q", in, got, err, want)
		}
	}
	if got, err := NormalizeHost("https://президент.рф/путь"); err != nil || !strings.HasPrefix(got, "xn--") {
		t.Errorf("IDN: %q, %v", got, err)
	}
	for _, bad := range []string{"", "localhost", "exa mple.com", "http://", "без-точки"} {
		if got, err := NormalizeHost(bad); err == nil {
			t.Errorf("NormalizeHost(%q) должен вернуть ошибку, получено %q", bad, got)
		}
	}
}

func failProbe(context.Context, string) ProbeResult {
	return ProbeResult{Detail: "read tcp: connection reset by peer"}
}

func okProbe(context.Context, string) ProbeResult {
	return ProbeResult{OK: true, Detail: "HTTP 200"}
}

func TestCheckAddsHostAndIPs(t *testing.T) {
	l := testLayout(t)
	opt := Options{
		Timeout: 50 * time.Millisecond,
		Add:     true,
		Probe:   failProbe,
		LookupIP: func(context.Context, string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		},
	}
	reports, err := Check(context.Background(), l, []string{"https://www.example.com/path"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if len(reports) != 1 {
		t.Fatalf("отчётов: %d", len(reports))
	}
	r := reports[0]
	if r.Host != "www.example.com" || r.Reachable || r.Excluded {
		t.Fatalf("неожиданный отчёт: %+v", r)
	}
	if !r.AddedHost || len(r.AddedIPs) != 1 || r.AddedIPs[0] != "93.184.216.34/32" {
		t.Fatalf("ожидалось добавление домена и IP: %+v", r)
	}
	if !HostInList([]byte(readList(t, l, UserHostListFile)), "www.example.com") {
		t.Error("домен не появился в list-general-user.txt")
	}
	if !strings.Contains(readList(t, l, "ipset-all.txt"), "93.184.216.34/32") {
		t.Error("IP не появился в ipset-all.txt")
	}
	if !strings.Contains(readList(t, l, AutoIpsetFile), "93.184.216.34/32") {
		t.Error("IP не сохранён в ipset-auto-user.txt")
	}
	// Старое содержимое и комментарий не потеряны.
	if !strings.Contains(readList(t, l, UserHostListFile), "domain.example.abc") {
		t.Error("существующее содержимое списка потеряно")
	}

	// Повторная проверка ничего не дублирует.
	reports, err = Check(context.Background(), l, []string{"www.example.com"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	r = reports[0]
	if !r.AlreadyInHostList || r.AddedHost || len(r.AddedIPs) != 0 {
		t.Errorf("повторное добавление: %+v", r)
	}
	if n := strings.Count(readList(t, l, UserHostListFile), "www.example.com"); n != 1 {
		t.Errorf("домен продублирован: %d", n)
	}
}

func TestCheckReachableNoChange(t *testing.T) {
	l := testLayout(t)
	before := readList(t, l, UserHostListFile)
	reports, err := Check(context.Background(), l, []string{"https://example.com"}, Options{
		Timeout: 50 * time.Millisecond, Add: true, Probe: okProbe, LookupIP: nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reports[0].Reachable || reports[0].AddedHost || len(reports[0].AddedIPs) != 0 {
		t.Errorf("загружающийся сайт не должен менять списки: %+v", reports[0])
	}
	if readList(t, l, UserHostListFile) != before {
		t.Error("list-general-user.txt изменён")
	}
	if _, err := os.Stat(filepath.Join(l.Lists, "ipset-all.txt")); !os.IsNotExist(err) {
		t.Error("ipset-all.txt не должен создаваться")
	}
}

func TestCheckAddDisabled(t *testing.T) {
	l := testLayout(t)
	before := readList(t, l, UserHostListFile)
	reports, err := Check(context.Background(), l, []string{"example.com"}, Options{
		Timeout: 50 * time.Millisecond, Add: false, Probe: failProbe,
	})
	if err != nil {
		t.Fatal(err)
	}
	if reports[0].Reachable || reports[0].AddedHost {
		t.Errorf("неожиданный отчёт: %+v", reports[0])
	}
	if readList(t, l, UserHostListFile) != before {
		t.Error("список изменён при Add=false")
	}
}

func TestCheckExcludedHostAndIP(t *testing.T) {
	l := testLayout(t)
	writeList(t, l, "list-exclude-user.txt", "blocked.example\r\n")
	reports, err := Check(context.Background(), l, []string{"https://blocked.example/"}, Options{
		Timeout: 50 * time.Millisecond, Add: true, Probe: failProbe,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reports[0].Excluded || reports[0].AddedHost || len(reports[0].AddedIPs) != 0 {
		t.Errorf("исключённый домен не должен добавляться: %+v", reports[0])
	}

	// Домен добавится, но IP из ipset-exclude (127.0.0.0/8) — нет.
	reports, err = Check(context.Background(), l, []string{"example.com"}, Options{
		Timeout: 50 * time.Millisecond, Add: true, Probe: failProbe,
		LookupIP: func(context.Context, string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("127.0.0.1")}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reports[0].AddedHost || len(reports[0].AddedIPs) != 0 {
		t.Errorf("IP из исключения не должен добавляться: %+v", reports[0])
	}
	if _, err := os.Stat(filepath.Join(l.Lists, AutoIpsetFile)); !os.IsNotExist(err) {
		t.Error("исключённый IP не должен попадать в ipset-auto-user.txt")
	}
}

func TestIPCoveredAndReapply(t *testing.T) {
	l := testLayout(t)
	writeList(t, l, "ipset-all.txt", "93.184.216.0/24\r\n")
	reports, err := Check(context.Background(), l, []string{"example.com"}, Options{
		Timeout: 50 * time.Millisecond, Add: true, Probe: failProbe,
		LookupIP: func(context.Context, string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reports[0].AddedHost || len(reports[0].AddedIPs) != 0 {
		t.Errorf("IP уже в /24, добавлять его в ipset не нужно: %+v", reports[0])
	}
	if !strings.Contains(readList(t, l, AutoIpsetFile), "93.184.216.34/32") {
		t.Error("IP должен сохраняться в ipset-auto-user.txt даже при покрытии /24")
	}

	// Имитируем обновление списка из репозитория: строка с /24 пропала.
	writeList(t, l, "ipset-all.txt", "1.2.3.0/24\r\n")
	n, err := ReapplyAutoIPs(l)
	if err != nil || n != 1 {
		t.Fatalf("ReapplyAutoIPs: %d, %v", n, err)
	}
	if !strings.Contains(readList(t, l, "ipset-all.txt"), "93.184.216.34/32") {
		t.Error("автоIP не восстановлен в ipset-all.txt")
	}
	if !strings.Contains(readList(t, l, "ipset-all.txt"), "1.2.3.0/24") {
		t.Error("скачанный список потерян")
	}
	if n, _ := ReapplyAutoIPs(l); n != 0 {
		t.Errorf("повторный ReapplyAutoIPs добавил %d строк", n)
	}
}

func TestCheckIPLiteralAndLookupError(t *testing.T) {
	l := testLayout(t)
	reports, err := Check(context.Background(), l, []string{"https://192.0.2.10/x"}, Options{
		Timeout: 50 * time.Millisecond, Add: true, Probe: failProbe,
	})
	if err != nil {
		t.Fatal(err)
	}
	if reports[0].Host != "192.0.2.10" || !reports[0].AddedHost && len(reports[0].AddedIPs) != 1 {
		t.Errorf("IP-литерал: %+v", reports[0])
	}
	if reports[0].AddedHost {
		t.Error("IP-литерал не должен попадать в hostlist")
	}
	reports, err = Check(context.Background(), l, []string{"nodns.example"}, Options{
		Timeout: 50 * time.Millisecond, Add: true, Probe: failProbe,
		LookupIP: func(context.Context, string) ([]net.IP, error) {
			return nil, errors.New("no such host")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reports[0].AddedHost || !strings.Contains(reports[0].Message, "не удалось получить IP") {
		t.Errorf("ошибка DNS не должна мешать добавлению домена: %+v", reports[0])
	}
}

func TestHostInListAndIPInIpset(t *testing.T) {
	hosts := []byte("# comment\r\nYouTube.COM\r\nfoo.example # inline\r\n")
	if !HostInList(hosts, "youtube.com") || !HostInList(hosts, "foo.example") {
		t.Error("HostInList не нашёл существующие домены")
	}
	if HostInList(hosts, "example.com") {
		t.Error("HostInList нашёл лишний домен")
	}
	ips := []byte("10.0.0.0/8\r\n203.0.113.5\r\n2001:db8::/32\r\n")
	if !IPInIpset(ips, net.ParseIP("10.2.3.4")) || !IPInIpset(ips, net.ParseIP("203.0.113.5")) ||
		!IPInIpset(ips, net.ParseIP("2001:db8::1")) {
		t.Error("IPInIpset не нашёл покрытие")
	}
	if IPInIpset(ips, net.ParseIP("192.0.2.1")) {
		t.Error("IPInIpset нашёл лишний IP")
	}
}
