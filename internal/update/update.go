// Package update скачивает обновляемые данные из репозитория Flowseal.
package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"zapretctl/internal/zapret"
)

// IpsetURL — тот же адрес, что использует :ipset_update в service.bat.
const IpsetURL = "https://raw.githubusercontent.com/Flowseal/zapret-discord-youtube/refs/heads/main/.service/ipset-service.txt"

const maxIpsetSize = 64 << 20

// Ipset скачивает список IP и атомарно заменяет lists\ipset-all.txt.
// Возвращает размер нового файла в байтах.
func Ipset(ctx context.Context, layout zapret.Layout) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, IpsetURL, nil)
	if err != nil {
		return 0, err
	}
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("скачивание ipset: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("скачивание ipset: сервер вернул %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxIpsetSize+1))
	if err != nil {
		return 0, fmt.Errorf("чтение ipset: %w", err)
	}
	if len(body) > maxIpsetSize {
		return 0, fmt.Errorf("ipset больше %d байт — отказ", maxIpsetSize)
	}
	if len(body) == 0 {
		return 0, errors.New("получен пустой ipset — lists\\ipset-all.txt не изменён")
	}

	dst := filepath.Join(layout.Lists, "ipset-all.txt")
	tmp, err := os.CreateTemp(layout.Lists, "ipset-all-*.tmp")
	if err != nil {
		return 0, err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return 0, err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		os.Remove(tmpName)
		return 0, err
	}
	return len(body), nil
}
