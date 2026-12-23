package update

import (
	"context"
	"fmt"
	"io"
	"net/http"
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

// UpdateLists скачивает ipset и списки узлов и вливает их в локальные файлы
// (см. mergeFile). Сначала скачивается всё: если хотя бы один файл не
// скачался или пуст, ни один локальный файл не изменяется. Backup — каталог
// резервных копий изменённых файлов, пустой, если ничего не изменилось.
func UpdateLists(ctx context.Context, layout zapret.Layout) (ListsResult, error) {
	var res ListsResult
	ipset, err := FetchIpset(ctx)
	if err != nil {
		return res, err
	}
	files, err := FetchHostLists(ctx)
	if err != nil {
		return res, err
	}
	backup := ListsBackupDir(layout)
	if res.Ipset, err = MergeIpset(layout, backup, ipset); err != nil {
		return res, err
	}
	if res.Hosts, err = MergeHostLists(layout, backup, files); err != nil {
		return res, err
	}
	res.Backup = backup
	if !res.Ipset.Changed && !anyChanged(res.Hosts) {
		res.Backup = ""
	}
	return res, nil
}

func anyChanged(updates []ListUpdate) bool {
	for _, u := range updates {
		if u.Changed {
			return true
		}
	}
	return false
}
