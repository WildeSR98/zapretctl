package update

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// URL-ы взяты из :service_check_updates в service.bat.
const (
	VersionURL  = "https://raw.githubusercontent.com/Flowseal/zapret-discord-youtube/main/.service/version.txt"
	ReleasesURL = "https://github.com/Flowseal/zapret-discord-youtube/releases/tag/"
	LatestURL   = "https://github.com/Flowseal/zapret-discord-youtube/releases/latest"
)

var localVersionRe = regexp.MustCompile(`(?im)^\s*set\s+"LOCAL_VERSION=([^"]+)"`)

// LocalVersion читает LOCAL_VERSION из service.bat — единственного места,
// где версия указана в этой сборке.
func LocalVersion(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "service.bat"))
	if err != nil {
		return "", fmt.Errorf("чтение service.bat: %w", err)
	}
	m := localVersionRe.FindSubmatch(data)
	if m == nil {
		return "", fmt.Errorf("в service.bat не найдена строка LOCAL_VERSION=...")
	}
	return strings.TrimSpace(string(m[1])), nil
}

// CheckVersion возвращает локальную и последнюю версии из репозитория.
// Само сравнение версий делает вызывающий код: формат версий может быть любой.
func CheckVersion(ctx context.Context, root string) (local, remote string, err error) {
	local, err = LocalVersion(root)
	if err != nil {
		return "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, VersionURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Cache-Control", "no-cache")
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("проверка версии: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("проверка версии: сервер вернул %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256))
	if err != nil {
		return "", "", err
	}
	remote = strings.TrimSpace(string(body))
	if remote == "" || len(remote) > 64 || strings.ContainsAny(remote, " \t\r\n") {
		return "", "", fmt.Errorf("проверка версии: неожиданный ответ %q", remote)
	}
	return local, remote, nil
}
