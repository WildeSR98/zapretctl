package update

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"zapretctl/internal/zapret"
)

// ListsRawBase — каталог lists репозитория Flowseal в ветке main.
const ListsRawBase = "https://raw.githubusercontent.com/Flowseal/zapret-discord-youtube/main/lists/"

// RepoHostLists — файлы списков, которые можно безопасно обновлять из
// репозитория (пользовательские *-user.txt не трогаем).
var RepoHostLists = []string{
	"list-general.txt",
	"list-google.txt",
	"list-exclude.txt",
	"ipset-exclude.txt",
}

// ListUpdate — результат обновления одного файла.
type ListUpdate struct {
	Name  string `json:"name"`
	Bytes int    `json:"bytes"`
}

// FetchedList — скачанный, но ещё не записанный список.
type FetchedList struct {
	Name string
	Data []byte
}

// FetchHostLists скачивает репозитарные hostlist/исключения. Если хотя бы
// один файл не скачался или пуст, возвращается ошибка — целиком.
func FetchHostLists(ctx context.Context) ([]FetchedList, error) {
	return fetchHostListsFrom(ctx, ListsRawBase)
}

func fetchHostListsFrom(ctx context.Context, baseURL string) ([]FetchedList, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	var files []FetchedList
	for _, name := range RepoHostLists {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		u := strings.TrimRight(baseURL, "/") + "/" + name
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "zapretctl")
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("скачивание %s: %w", name, err)
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, fmt.Errorf("скачивание %s: сервер вернул %s", name, resp.Status)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("чтение %s: %w", name, err)
		}
		if len(data) == 0 {
			return nil, fmt.Errorf("%s: получен пустой файл", name)
		}
		if strings.HasPrefix(strings.TrimSpace(string(data)), "<") {
			return nil, fmt.Errorf("%s: вместо списка получен HTML", name)
		}
		files = append(files, FetchedList{Name: name, Data: data})
	}
	return files, nil
}

// StoreHostLists заменяет файлы в lists скачанными списками: сначала пишутся
// все временные файлы, и только потом заменяются цели.
func StoreHostLists(layout zapret.Layout, files []FetchedList) ([]ListUpdate, error) {
	if err := os.MkdirAll(layout.Lists, 0o755); err != nil {
		return nil, err
	}
	type pending struct {
		name string
		tmp  string
		size int
	}
	var pend []pending
	cleanup := func() {
		for _, p := range pend {
			_ = os.Remove(p.tmp)
		}
	}
	for _, f := range files {
		tmp, err := os.CreateTemp(layout.Lists, ".zapretctl-list-*.tmp")
		if err != nil {
			cleanup()
			return nil, err
		}
		name := tmp.Name()
		if _, err := tmp.Write(f.Data); err != nil {
			tmp.Close()
			os.Remove(name)
			cleanup()
			return nil, err
		}
		if err := tmp.Close(); err != nil {
			os.Remove(name)
			cleanup()
			return nil, err
		}
		_ = os.Chmod(name, 0o644)
		pend = append(pend, pending{name: f.Name, tmp: name, size: len(f.Data)})
	}
	updates := make([]ListUpdate, 0, len(pend))
	for i, p := range pend {
		dst := filepath.Join(layout.Lists, p.name)
		if err := os.Rename(p.tmp, dst); err != nil {
			for _, rest := range pend[i:] {
				_ = os.Remove(rest.tmp)
			}
			return updates, fmt.Errorf("замена %s: %w", p.name, err)
		}
		updates = append(updates, ListUpdate{Name: p.name, Bytes: p.size})
	}
	return updates, nil
}

// UpdateHostLists скачивает репозитарные hostlist/исключения и атомарно
// заменяет ими файлы в lists. Если хотя бы один файл не скачался или пуст,
// ни один файл не изменяется.
func UpdateHostLists(ctx context.Context, layout zapret.Layout) ([]ListUpdate, error) {
	files, err := FetchHostLists(ctx)
	if err != nil {
		return nil, err
	}
	return StoreHostLists(layout, files)
}

// UpdateLists обновляет ipset и списки узлов как единое целое: сначала
// скачивается всё, и только затем файлы заменяются.
func UpdateLists(ctx context.Context, layout zapret.Layout) (ipsetSize int, hostLists []ListUpdate, err error) {
	ipset, err := FetchIpset(ctx)
	if err != nil {
		return 0, nil, err
	}
	files, err := FetchHostLists(ctx)
	if err != nil {
		return 0, nil, err
	}
	if err := StoreIpset(layout, ipset); err != nil {
		return 0, nil, err
	}
	hostLists, err = StoreHostLists(layout, files)
	return len(ipset), hostLists, err
}
