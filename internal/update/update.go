// Package update скачивает обновляемые данные из репозитория Flowseal.
package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"zapretctl/internal/zapret"
)

// IpsetURL — тот же адрес, что использует :ipset_update в service.bat.
const IpsetURL = "https://raw.githubusercontent.com/Flowseal/zapret-discord-youtube/refs/heads/main/.service/ipset-service.txt"

const maxIpsetSize = 64 << 20

// FetchIpset скачивает актуальный lists\ipset-all.txt.
func FetchIpset(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, IpsetURL, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("скачивание ipset: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("скачивание ipset: сервер вернул %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxIpsetSize+1))
	if err != nil {
		return nil, fmt.Errorf("чтение ipset: %w", err)
	}
	if len(body) > maxIpsetSize {
		return nil, fmt.Errorf("ipset больше %d байт — отказ", maxIpsetSize)
	}
	if len(body) == 0 {
		return nil, errors.New("получен пустой ipset — lists\\ipset-all.txt не изменён")
	}
	return body, nil
}

// Ipset скачивает список IP и вливает его в lists\ipset-all.txt: добавленное
// пользователем сохраняется, записи, удалённые upstream, уходят.
func Ipset(ctx context.Context, layout zapret.Layout) (ListUpdate, error) {
	body, err := FetchIpset(ctx)
	if err != nil {
		return ListUpdate{}, err
	}
	return MergeIpset(layout, ListsBackupDir(layout), body)
}
