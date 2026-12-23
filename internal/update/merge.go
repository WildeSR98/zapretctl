package update

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"zapretctl/internal/fileutil"
	"zapretctl/internal/listmerge"
	"zapretctl/internal/zapret"
)

// ListUpdate — итог слияния одного списка.
type ListUpdate struct {
	Name    string `json:"name"`
	Bytes   int    `json:"bytes"` // размер нового файла
	Added   int    `json:"added"` // новые записи upstream
	Removed int    `json:"removed"`
	Kept    int    `json:"kept"`
	Changed bool   `json:"changed"`
	// NoBase — прежней версии upstream ещё не было: всё прежнее сохранено.
	NoBase bool `json:"noBase"`
}

// Summary описывает итог слияния одной строкой — для журнала и интерфейса.
func (u ListUpdate) Summary() string {
	if u.NoBase {
		return fmt.Sprintf("первое обновление без базы upstream: прежние записи сохранены (%d), новых: %d", u.Kept, u.Added)
	}
	return u.result().Summary()
}

func (u ListUpdate) result() listmerge.Result {
	return listmerge.Result{Added: u.Added, Removed: u.Removed, Kept: u.Kept, Changed: u.Changed}
}

// ListsResult — итог обновления ipset и списков узлов.
type ListsResult struct {
	Ipset  ListUpdate   `json:"ipset"`
	Hosts  []ListUpdate `json:"hosts"`
	Backup string       `json:"backup"`
}

// BaseDir — каталог, где хранятся прежние версии списков из репозитория
// (utils\lists-base): по ним слияние отличает записи пользователя от записей
// upstream.
func BaseDir(layout zapret.Layout) string {
	return filepath.Join(layout.Utils, "lists-base")
}

// ListsBackupDir — каталог резервных копий списков перед очередным
// обновлением (utils\backups\lists\<время>). Создаётся, только когда какой-то
// из списков действительно изменился.
func ListsBackupDir(layout zapret.Layout) string {
	return filepath.Join(layout.Utils, "backups", "lists", time.Now().Format("20060102-150405"))
}

// MergeIpset вливает скачанный ipset в lists\ipset-all.txt: добавленное
// пользователем сохраняется, записи, удалённые upstream, уходят.
func MergeIpset(layout zapret.Layout, backup string, body []byte) (ListUpdate, error) {
	return mergeFile(filepath.Join(layout.Lists, "ipset-all.txt"),
		filepath.Join(BaseDir(layout), "ipset-all.txt"), backup, body)
}

// MergeHostLists вливает скачанные списки в lists. Неизменённые файлы не
// переписываются.
func MergeHostLists(layout zapret.Layout, backup string, files []FetchedList) ([]ListUpdate, error) {
	updates := make([]ListUpdate, 0, len(files))
	for _, f := range files {
		res, err := mergeFile(filepath.Join(layout.Lists, f.Name),
			filepath.Join(BaseDir(layout), f.Name), backup, f.Data)
		if err != nil {
			return updates, err
		}
		updates = append(updates, res)
	}
	return updates, nil
}

// mergeFile вливает upstream в список path трёхсторонним слиянием с прежней
// версией upstream из baseFile. Если файл изменился, прежний сохраняется в
// backup (если файл уже был), затем пишется новый; новая версия upstream
// становится базой.
func mergeFile(path, baseFile, backup string, upstream []byte) (ListUpdate, error) {
	up := ListUpdate{Name: filepath.Base(path)}
	local, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return up, err
	}
	base, err := os.ReadFile(baseFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return up, err
	}
	res := listmerge.Merge(local, base, upstream, nil)
	up.Added, up.Removed, up.Kept, up.Changed, up.NoBase = res.Added, res.Removed, res.Kept, res.Changed, base == nil
	up.Bytes = len(local)
	if res.Changed {
		if _, err := os.Stat(path); err == nil {
			if err := fileutil.WriteAtomic(filepath.Join(backup, up.Name), local, 0o644); err != nil {
				return up, err
			}
		}
		if err := fileutil.WriteAtomic(path, res.Data, 0o644); err != nil {
			return up, err
		}
		up.Bytes = len(res.Data)
	}
	if !bytes.Equal(base, upstream) {
		if err := fileutil.WriteAtomic(baseFile, upstream, 0o644); err != nil {
			return up, err
		}
	}
	return up, nil
}

// HostsBaseFile — прежняя версия блока hosts из репозитория.
func HostsBaseFile(layout zapret.Layout) string {
	return filepath.Join(BaseDir(layout), "hosts")
}

// MergeHosts вливает скачанный блок upstream в системный hosts. Блок между
// маркерами zapretctl сливается с прежней версией upstream (base): записи,
// добавленные не из upstream, сохраняются, удалённые upstream уходят. Записи,
// уже стоящие в hosts вне блока, повторно не добавляются. Возвращает новый
// hosts и признак того, что его нужно записать.
func MergeHosts(existing, base, upstream []byte) (merged []byte, res listmerge.Result) {
	ours, elsewhere := splitHostsBlock(existing)
	res = listmerge.Merge(ours, base, upstream, elsewhere)
	if res.Changed {
		merged = PutHostsBlock(existing, res.Data)
	}
	return merged, res
}

// splitHostsBlock возвращает содержимое блока zapretctl и всё остальное
// из hosts. Блока нет — содержимое пусто, остальное — весь файл.
func splitHostsBlock(existing []byte) (block, elsewhere []byte) {
	start, end, ok := findHostsBlock(existing)
	if !ok {
		return nil, existing
	}
	inner := string(existing[start:end])
	if i := strings.IndexByte(inner, '\n'); i >= 0 {
		inner = inner[i+1:] // без строки открывающего маркера
	}
	if j := strings.Index(inner, hostsEnd); j >= 0 {
		inner = inner[:j] // без закрывающего маркера
	}
	return []byte(inner), append(append([]byte{}, existing[:start]...), existing[end:]...)
}
