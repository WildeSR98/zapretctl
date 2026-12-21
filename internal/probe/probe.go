// Package probe проверяет доступность целей из utils\targets.txt.
package probe

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"zapretctl/internal/winproc"
)

// Target — одна цель из targets.txt. Для строки PING:ip URL пуст, а Ping
// содержит адрес. ICMP-проверка в скелет не входит.
type Target struct {
	Name string
	URL  string
	Ping string
}

var targetLine = regexp.MustCompile(`^\s*([A-Za-z0-9_]+)\s*=\s*"(.+)"\s*$`)

// LoadTargets читает targets.txt в формате `Key = "https://host/path"`.
// Комментарии и строки другого вида пропускаются.
func LoadTargets(path string) ([]Target, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var out []Target
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		m := targetLine.FindStringSubmatch(strings.TrimSpace(sc.Text()))
		if m == nil {
			continue
		}
		t := Target{Name: m[1]}
		if v := strings.TrimSpace(strings.TrimPrefix(m[2], "PING:")); v != m[2] {
			t.Ping = v
		} else {
			t.URL = m[2]
		}
		out = append(out, t)
	}
	return out, sc.Err()
}

// Result — итог одной проверки.
type Result struct {
	Target Target
	OK     bool
	Detail string
}

// CheckAll проверяет цели параллельно, не более workers одновременно.
// Порядок результатов совпадает с порядком targets.
func CheckAll(ctx context.Context, targets []Target, timeout time.Duration, workers int) []Result {
	if workers < 1 {
		workers = 1
	}
	results := make([]Result, len(targets))
	client := &http.Client{Timeout: timeout}
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = check(ctx, client, t)
		}()
	}
	wg.Wait()
	return results
}

func check(ctx context.Context, client *http.Client, t Target) Result {
	if t.URL == "" {
		if t.Ping == "" {
			return Result{Target: t, Detail: "пустая цель"}
		}
		return ping(ctx, client.Timeout, t)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.URL, nil)
	if err != nil {
		return Result{Target: t, Detail: short(err.Error())}
	}
	// Range: bytes=0-0 — получаем всего пару байт тела, но полноценный TLS-хендшейк.
	req.Header.Set("Range", "bytes=0-0")
	resp, err := client.Do(req)
	if err != nil {
		return Result{Target: t, Detail: short(err.Error())}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	// Любой HTTP-ответ означает, что соединение (включая TLS) состоялось.
	return Result{Target: t, OK: true, Detail: fmt.Sprintf("HTTP %d", resp.StatusCode)}
}

// ping проверяет PING:... цель через системный ping.exe (ICMP).
func ping(ctx context.Context, timeout time.Duration, t Target) Result {
	ms := int(timeout / time.Millisecond)
	if ms <= 0 {
		ms = 5000
	}
	cctx, cancel := context.WithTimeout(ctx, timeout+2*time.Second)
	defer cancel()
	out, err := winproc.Hide(exec.CommandContext(cctx, "ping", "-n", "1", "-w", strconv.Itoa(ms), t.Ping)).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if i := strings.LastIndexAny(msg, "\r\n"); i >= 0 {
			msg = msg[i+1:]
		}
		if msg == "" {
			msg = "нет ответа"
		}
		return Result{Target: t, Detail: short("ping: " + msg)}
	}
	return Result{Target: t, OK: true, Detail: "ping OK"}
}

func short(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > 140 {
		return string(r[:140]) + "…"
	}
	return s
}
