// Package dpi — Go-порт DPI-чекеров из utils\test zapret.ps1: проверка
// заморозки TCP-соединения на 16–20 КБ через suite.v2.json от
// hyperion-cs/dpi-checkers.
package dpi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// SuiteURL — источник целей, как в Get-DpiSuite из test zapret.ps1.
const SuiteURL = "https://hyperion-cs.github.io/dpi-checkers/ru/tcp-16-20/suite.v2.json"

// Server — одна цель DPI-проверки.
type Server struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Country  string `json:"country"`
	Host     string `json:"host"`
}

// FetchSuite скачивает список целей.
func FetchSuite(ctx context.Context) ([]Server, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, SuiteURL, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("загрузка DPI suite: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("загрузка DPI suite: сервер вернул %s", resp.Status)
	}
	var all []Server
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&all); err != nil {
		return nil, fmt.Errorf("разбор DPI suite: %w", err)
	}
	out := all[:0]
	for _, s := range all {
		if s.Host != "" && s.ID != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("DPI suite пуст")
	}
	return out, nil
}

// Case — результат одной из трёх проверок (HTTP/1.1, TLS1.2, TLS1.3).
type Case struct {
	Label     string
	Status    string // OK, FAIL, UNSUP, LIKELY_BLOCKED
	Code      string // HTTP-код или "-"
	UpBytes   int64
	DownBytes int64
	Elapsed   time.Duration
	Detail    string
}

// Result — результаты всех проверок одной цели.
type Result struct {
	Server Server
	Cases  []Case
}

// PayloadSize — размер тела POST, как $dpiRangeBytes в PowerShell-версии.
const PayloadSize = 65536

type protocolCase struct {
	label  string
	minVer uint16
	maxVer uint16
}

var protocolCases = []protocolCase{
	{label: "HTTP/1.1"},
	{label: "TLS1.2", minVer: tls.VersionTLS12, maxVer: tls.VersionTLS12},
	{label: "TLS1.3", minVer: tls.VersionTLS13, maxVer: tls.VersionTLS13},
}

// CheckAll проверяет цели параллельно (не более workers), внутри цели три
// протокола идут последовательно. Порядок результатов совпадает с порядком servers.
func CheckAll(ctx context.Context, servers []Server, timeout time.Duration, workers int) []Result {
	if workers < 1 {
		workers = 1
	}
	payload := make([]byte, PayloadSize)
	if _, err := rand.Read(payload); err != nil {
		for i := range payload {
			payload[i] = byte(i)
		}
	}
	results := make([]Result, len(servers))
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i, s := range servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			res := Result{Server: s}
			for _, pc := range protocolCases {
				res.Cases = append(res.Cases, probe(ctx, s.Host, pc, payload, timeout))
			}
			results[i] = res
		}()
	}
	wg.Wait()
	return results
}

type countingReader struct {
	r io.Reader
	n atomic.Int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

func probe(parent context.Context, host string, pc protocolCase, payload []byte, timeout time.Duration) Case {
	res := Case{Label: pc.label, Code: "-"}
	start := time.Now()
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	body := &countingReader{r: bytes.NewReader(payload)}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+host+"/", body)
	if err != nil {
		res.Status, res.Detail = "FAIL", shortErr(err)
		return res
	}
	req.ContentLength = int64(len(payload))
	req.Header.Set("Range", "bytes=0-65535")
	req.Header.Set("User-Agent", "zapretctl-dpi")

	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if pc.minVer != 0 {
		tlsCfg.MinVersion, tlsCfg.MaxVersion = pc.minVer, pc.maxVer
	}
	tr := &http.Transport{
		Proxy:              nil, // проверяем прямое соединение, без системного прокси
		DialContext:        (&net.Dialer{Timeout: timeout}).DialContext,
		TLSClientConfig:    tlsCfg,
		ForceAttemptHTTP2:  false,
		DisableCompression: true,
		DisableKeepAlives:  true,
	}
	client := &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	defer tr.CloseIdleConnections()

	resp, err := client.Do(req)
	res.UpBytes = body.n.Load()
	if err != nil {
		res.Elapsed = time.Since(start)
		switch {
		case isTimeout(err):
			if res.UpBytes > 0 && res.Elapsed >= timeout*8/10 {
				res.Status = "LIKELY_BLOCKED"
				res.Detail = fmt.Sprintf("таймаут: отправлено %.1f КБ, ответа нет", float64(res.UpBytes)/1024)
			} else {
				res.Status, res.Detail = "FAIL", "таймаут"
			}
		case isUnsupported(err):
			res.Status, res.Detail = "UNSUP", shortErr(err)
		default:
			res.Status, res.Detail = "FAIL", shortErr(err)
		}
		return res
	}
	defer resp.Body.Close()
	res.Code = strconv.Itoa(resp.StatusCode)
	// Тело ответа для диагноза не важно; читаем немного, чтобы получить
	// представление о volume, но не ждём бесконечно (ctx ограничен timeout).
	n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	res.DownBytes = n
	res.Elapsed = time.Since(start)
	res.Status = "OK"
	return res
}

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func isUnsupported(err error) bool {
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "protocol version") || strings.Contains(s, "unsupported protocol") ||
		strings.Contains(s, "no supported versions") || strings.Contains(s, "does not support")
}

func shortErr(err error) string {
	s := strings.Join(strings.Fields(err.Error()), " ")
	r := []rune(s)
	if len(r) > 140 {
		return string(r[:140]) + "…"
	}
	return s
}
