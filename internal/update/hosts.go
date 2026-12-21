package update

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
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
	if len(body) == 0 {
		return nil, fmt.Errorf("скачивание hosts: получен пустой файл")
	}
	first, _ := firstLastNonEmpty(body)
	if first == "" {
		return nil, fmt.Errorf("скачивание hosts: в файле нет ни одной строки")
	}
	return body, nil
}

// firstLastNonEmpty возвращает первую и последнюю непустые строки блока —
// именно их наличие в hosts проверяет оригинальный :hosts_update.
func firstLastNonEmpty(block []byte) (first, last string) {
	for _, line := range strings.Split(strings.ReplaceAll(string(block), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if first == "" {
			first = line
		}
		last = line
	}
	return first, last
}

// HostsNeedsUpdate сообщает, что в текущем hosts нет первой или последней
// непустой строки рекомендуемого блока.
func HostsNeedsUpdate(existing, block []byte) bool {
	first, last := firstLastNonEmpty(block)
	if first == "" {
		return false
	}
	s := string(existing)
	return !strings.Contains(s, first) || !strings.Contains(s, last)
}

// AppendHostsBlock дописывает блок в конец hosts, обрамляя его маркерами
// zapretctl, чтобы изменения можно было найти и удалить вручную.
func AppendHostsBlock(existing, block []byte) []byte {
	var b bytes.Buffer
	b.Write(existing)
	if len(existing) > 0 && !bytes.HasSuffix(existing, []byte("\n")) {
		b.WriteString("\r\n")
	}
	b.WriteString("\r\n# >>> zapret-discord-youtube hosts (added by zapretctl) >>>\r\n")
	normalized := strings.TrimRight(strings.ReplaceAll(strings.ReplaceAll(string(block), "\r\n", "\n"), "\r", "\n"), "\n")
	b.WriteString(strings.ReplaceAll(normalized, "\n", "\r\n"))
	b.WriteString("\r\n# <<< zapret-discord-youtube hosts (added by zapretctl) <<<\r\n")
	return b.Bytes()
}

// ApplyHosts сохраняет резервную копию hosts, дописывает блок и возвращает
// путь к резервной копии. Нужны права на запись в системный hosts.
func ApplyHosts(path string, block []byte) (backupPath string, err error) {
	existing, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("чтение %s: %w", path, err)
	}
	backupPath = path + ".zapretctl.bak"
	if err := os.WriteFile(backupPath, existing, 0o644); err != nil {
		return "", fmt.Errorf("создание резервной копии %s: %w", backupPath, err)
	}
	merged := AppendHostsBlock(existing, block)
	if err := os.WriteFile(path, merged, 0o644); err != nil {
		return "", fmt.Errorf("запись %s: %w", path, err)
	}
	return backupPath, nil
}
