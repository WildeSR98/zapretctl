package update

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"zapretctl/internal/fileutil"
	"zapretctl/internal/listmerge"
	"zapretctl/internal/zapret"
)

// HostsURL — тот же адрес, что в :hosts_update из service.bat.
const HostsURL = "https://raw.githubusercontent.com/Flowseal/zapret-discord-youtube/refs/heads/main/.service/hosts"

// HostsPath возвращает путь к системному файлу hosts.
func HostsPath() string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return filepath.Join(root, "System32", "drivers", "etc", "hosts")
}

// FetchHosts скачивает рекомендуемый блок hosts из репозитория Flowseal.
func FetchHosts(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, HostsURL, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("скачивание hosts: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("скачивание hosts: сервер вернул %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if len(strings.Fields(string(body))) == 0 {
		return nil, fmt.Errorf("скачивание hosts: получен пустой файл")
	}
	return body, nil
}

const (
	hostsBegin = "# >>> zapret-discord-youtube hosts (added by zapretctl) >>>"
	hostsEnd   = "# <<< zapret-discord-youtube hosts (added by zapretctl) <<<"
)

// PutHostsBlock заменяет в hosts блок между маркерами zapretctl новым, а если
// маркеров ещё нет — дописывает блок в конец.
func PutHostsBlock(existing, block []byte) []byte {
	marked := func() []byte {
		normalized := strings.TrimRight(strings.ReplaceAll(strings.ReplaceAll(string(block), "\r\n", "\n"), "\r", "\n"), "\n")
		return []byte(hostsBegin + "\r\n" + strings.ReplaceAll(normalized, "\n", "\r\n") + "\r\n" + hostsEnd + "\r\n")
	}
	if start, end, ok := findHostsBlock(existing); ok {
		var out bytes.Buffer
		out.Write(existing[:start])
		out.Write(marked())
		out.Write(existing[end:])
		return out.Bytes()
	}
	var b bytes.Buffer
	b.Write(existing)
	if len(existing) > 0 && !bytes.HasSuffix(existing, []byte("\n")) {
		b.WriteString("\r\n")
	}
	b.WriteString("\r\n")
	b.Write(marked())
	return b.Bytes()
}

// findHostsBlock возвращает границы блока между маркерами zapretctl — от
// начала строки с открывающим маркером до конца строки с закрывающим.
func findHostsBlock(existing []byte) (start, end int, ok bool) {
	s := string(existing)
	start = strings.Index(s, hostsBegin)
	if start < 0 || start > 0 && s[start-1] != '\n' {
		return 0, 0, false
	}
	rest := s[start+len(hostsBegin):]
	end = strings.Index(rest, hostsEnd)
	if end < 0 {
		return 0, 0, false
	}
	end += start + len(hostsBegin) + len(hostsEnd)
	switch {
	case strings.HasPrefix(s[end:], "\r\n"):
		end += 2
	case strings.HasPrefix(s[end:], "\n"):
		end++
	}
	return start, end, true
}

// HostsUpdate считает, что изменит в hosts скачанный блок (см. MergeHosts).
// Ничего не пишет: прежняя версия блока запоминается только в ApplyHosts.
func HostsUpdate(layout zapret.Layout, existing, block []byte) (listmerge.Result, error) {
	base, err := readHostsBase(layout)
	if err != nil {
		return listmerge.Result{}, err
	}
	_, res := MergeHosts(existing, base, block)
	return res, nil
}

// ApplyHosts сохраняет резервную копию hosts, вливает скачанный блок между
// маркеры zapretctl и запоминает его как прежнюю версию upstream. Нужны права
// на запись в системный hosts. Возвращает путь к резервной копии и итог
// слияния.
func ApplyHosts(layout zapret.Layout, path string, block []byte) (backupPath string, res listmerge.Result, err error) {
	existing, err := os.ReadFile(path)
	if err != nil {
		return "", res, fmt.Errorf("чтение %s: %w", path, err)
	}
	base, err := readHostsBase(layout)
	if err != nil {
		return "", res, err
	}
	backupPath = path + ".zapretctl.bak"
	if err := os.WriteFile(backupPath, existing, 0o644); err != nil {
		return "", res, fmt.Errorf("создание резервной копии %s: %w", backupPath, err)
	}
	merged, res := MergeHosts(existing, base, block)
	if res.Changed {
		if err := os.WriteFile(path, merged, 0o644); err != nil {
			return backupPath, res, fmt.Errorf("запись %s: %w", path, err)
		}
	}
	if err := fileutil.WriteAtomic(HostsBaseFile(layout), block, 0o644); err != nil {
		return backupPath, res, fmt.Errorf("запись прежней версии блока hosts: %w", err)
	}
	return backupPath, res, nil
}

func readHostsBase(layout zapret.Layout) ([]byte, error) {
	base, err := os.ReadFile(HostsBaseFile(layout))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("чтение прежней версии блока hosts: %w", err)
	}
	return base, nil
}
