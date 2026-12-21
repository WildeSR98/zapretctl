// Package selfupdate — автоматическое обновление сборки zapret из GitHub:
// проверка версии, скачивание zip с проверкой SHA-256 по digest GitHub API,
// резервная копия заменяемых файлов, накат новых и откат.
package selfupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"zapretctl/internal/sitelist"
	"zapretctl/internal/strategy"
	"zapretctl/internal/update"
	"zapretctl/internal/winservice"
	"zapretctl/internal/winws"
	"zapretctl/internal/zapret"
)

// ErrNeedAdmin возвращается, когда для остановки zapret перед обновлением
// нужны права администратора.
var ErrNeedAdmin = errors.New("требуются права администратора")

type Result struct {
	From          string `json:"from"`
	To            string `json:"to"`
	AlreadyLatest bool   `json:"alreadyLatest,omitempty"`
	BackupDir     string `json:"backupDir,omitempty"`
	FilesCopied   int    `json:"filesCopied"`
	FilesSkipped  int    `json:"filesSkipped"`
	Restarted     bool   `json:"restarted"`
	Message       string `json:"message"`
}

type Manifest struct {
	From        string   `json:"from"`
	To          string   `json:"to"`
	CreatedAt   string   `json:"createdAt"`
	Overwritten []string `json:"overwritten"`
	Added       []string `json:"added"`
}

type archiveStats struct {
	BackupDir string
	Copied    int
	Skipped   int
}

// InstallLatest проверяет версию и, если доступна новая, скачивает и
// устанавливает её поверх текущей сборки. Пользовательские списки, настройки,
// ipset-состояние, hosts и логи сохраняются. Запущенный zapret временно
// останавливается и после обновления запускается снова.
func InstallLatest(ctx context.Context, layout zapret.Layout, logf func(string, ...any)) (Result, error) {
	var res Result
	if logf == nil {
		logf = func(string, ...any) {}
	}
	local, remote, err := update.CheckVersion(ctx, layout.Root)
	if err != nil {
		return res, err
	}
	res.From, res.To = local, remote
	if local == remote {
		res.AlreadyLatest = true
		res.Message = "Установлена последняя версия: " + local
		return res, nil
	}

	state, installed, _ := winservice.Query(winservice.Name)
	serviceRunning := installed && (strings.EqualFold(state, "RUNNING") || strings.EqualFold(state, "START_PENDING"))
	snaps, snapErr := winws.TakeSnapshot()
	if snapErr != nil {
		logf("не удалось получить список запущенных winws.exe: %v", snapErr)
		snaps = nil
	}
	manualRestore := len(snaps) > 0 && !serviceRunning
	if (serviceRunning || manualRestore) && !winservice.IsElevated() {
		return res, fmt.Errorf("%w: для остановки zapret перед обновлением", ErrNeedAdmin)
	}

	logf("Доступна версия %s (установлена %s). Скачиваю и проверяю архив…", remote, local)
	dl, err := update.DownloadLatest(ctx, layout, nil)
	if err != nil {
		return res, err
	}
	res.To = dl.Tag
	logf("Архив %s скачан, SHA-256 %s.", filepath.Base(dl.Path), dl.SHA256)

	if serviceRunning {
		if err := winservice.Stop(); err != nil {
			return res, err
		}
		logf("Служба zapret остановлена на время обновления.")
	} else if manualRestore {
		if err := winws.StopAll(); err != nil {
			return res, err
		}
		logf("Запущенный winws.exe остановлен на время обновления.")
	}
	serviceReinstalled := false
	restart := func() {
		switch {
		case serviceRunning && !serviceReinstalled:
			if err := winservice.Start(); err != nil {
				logf("не удалось снова запустить службу zapret: %v", err)
			} else {
				res.Restarted = true
				logf("Служба zapret перезапущена.")
			}
		case manualRestore:
			if err := winws.RestoreSnapshot(snaps); err != nil {
				logf("не удалось восстановить winws.exe: %v", err)
			} else {
				res.Restarted = true
				logf("Запущенный winws.exe перезапущен.")
			}
		}
	}

	stats, err := applyArchive(layout, dl.Path, local, dl.Tag)
	res.BackupDir, res.FilesCopied, res.FilesSkipped = stats.BackupDir, stats.Copied, stats.Skipped
	if err != nil {
		restart()
		return res, err
	}
	if n, rerr := sitelist.ReapplyAutoIPs(layout); rerr != nil {
		logf("автоIP не восстановлены: %v", rerr)
	} else if n > 0 {
		logf("Восстановлено автоIP в ipset-all.txt: %d.", n)
	}
	if err := layout.MigrateGameFilter(); err != nil {
		logf("не удалось привести game_filter.enabled к формату этой версии: %v", err)
	}
	if installed {
		serviceReinstalled = true
		res.Restarted = reinstallService(layout, serviceRunning, logf)
	}
	restart()
	res.Message = fmt.Sprintf("Обновлено %s → %s, файлов: %d. Резервная копия: %s", local, dl.Tag, stats.Copied, stats.BackupDir)
	logf("%s", res.Message)
	return res, nil
}

// reinstallService пересоздаёт установленную службу zapret под новые файлы:
// её командная строка хранит старый движок и аргументы стратегии. Служба,
// которая работала, запускается снова, остановленная остаётся остановленной.
// Возвращает true, если служба в итоге работает.
func reinstallService(layout zapret.Layout, wasRunning bool, logf func(string, ...any)) bool {
	name := winservice.Strategy()
	if name == "" {
		logf("Не удалось определить стратегию службы zapret — переустановите её (zapretctl install ИМЯ), иначе она запускается со старой командной строкой.")
		return false
	}
	list, err := strategy.LoadDir(layout.Root)
	if err != nil {
		logf("не удалось прочитать стратегии, служба zapret осталась со старой командной строкой: %v", err)
		return false
	}
	s, ok := strategy.Find(list, name)
	if !ok {
		logf("Стратегия %q больше не входит в сборку — служба переустановлена со стратегией general.", name)
		if s, ok = strategy.Find(list, "general"); !ok {
			logf("в сборке нет стратегии general — служба zapret осталась со старой командной строкой.")
			return false
		}
	}
	if err := winservice.Install(layout, s.Name, s.Expand(layout.StrategyVars())); err != nil {
		logf("не удалось переустановить службу zapret: %v", err)
		return false
	}
	if !wasRunning {
		if err := winservice.Stop(); err != nil {
			logf("не удалось остановить службу zapret: %v", err)
			return false
		}
	}
	logf("Служба zapret переустановлена со стратегией %q.", s.Name)
	return wasRunning
}

// RollbackLast откатывает последнее автообновление по manifest.json.
func RollbackLast(layout zapret.Layout, logf func(string, ...any)) (Result, error) {
	var res Result
	if logf == nil {
		logf = func(string, ...any) {}
	}
	backupDir, m, err := loadLastManifest(layout)
	if err != nil {
		return res, err
	}
	res.From, res.To, res.BackupDir = m.From, m.To, backupDir

	state, installed, _ := winservice.Query(winservice.Name)
	serviceRunning := installed && (strings.EqualFold(state, "RUNNING") || strings.EqualFold(state, "START_PENDING"))
	snaps, _ := winws.TakeSnapshot()
	manualRestore := len(snaps) > 0 && !serviceRunning
	if (serviceRunning || manualRestore) && !winservice.IsElevated() {
		return res, fmt.Errorf("%w: для остановки zapret перед откатом", ErrNeedAdmin)
	}
	if serviceRunning {
		if err := winservice.Stop(); err != nil {
			return res, err
		}
	} else if manualRestore {
		if err := winws.StopAll(); err != nil {
			return res, err
		}
	}
	serviceReinstalled := false
	restart := func() {
		switch {
		case serviceRunning && !serviceReinstalled:
			if err := winservice.Start(); err != nil {
				logf("не удалось снова запустить службу zapret: %v", err)
			} else {
				res.Restarted = true
			}
		case manualRestore:
			if err := winws.RestoreSnapshot(snaps); err != nil {
				logf("не удалось восстановить winws.exe: %v", err)
			} else {
				res.Restarted = true
			}
		}
	}
	if err := restoreManifest(layout, backupDir, m); err != nil {
		restart()
		return res, err
	}
	_ = os.Remove(filepath.Join(layout.Utils, "backups", "last-update.json"))
	_, _ = sitelist.ReapplyAutoIPs(layout)
	// Файл остался в формате новой версии: 1.x прочитает «mode=all» как
	// неизвестный режим и выключит Game Filter.
	if err := layout.MigrateGameFilter(); err != nil {
		logf("не удалось привести game_filter.enabled к формату этой версии: %v", err)
	}
	if installed {
		serviceReinstalled = true
		res.Restarted = reinstallService(layout, serviceRunning, logf)
	}
	restart()
	res.Message = "Откат выполнен: версия " + m.From
	logf("%s", res.Message)
	return res, nil
}

func loadLastManifest(layout zapret.Layout) (string, Manifest, error) {
	var m Manifest
	data, err := os.ReadFile(filepath.Join(layout.Utils, "backups", "last-update.json"))
	if err != nil {
		return "", m, errors.New("нет сохранённой резервной копии обновления")
	}
	var last struct {
		BackupDir string `json:"backupDir"`
	}
	if err := json.Unmarshal(data, &last); err != nil || last.BackupDir == "" {
		return "", m, errors.New("повреждён last-update.json")
	}
	mb, err := os.ReadFile(filepath.Join(last.BackupDir, "manifest.json"))
	if err != nil {
		return "", m, fmt.Errorf("чтение manifest.json: %w", err)
	}
	if err := json.Unmarshal(mb, &m); err != nil {
		return "", m, fmt.Errorf("разбор manifest.json: %w", err)
	}
	return last.BackupDir, m, nil
}

func restoreManifest(layout zapret.Layout, backupDir string, m Manifest) error {
	for _, rel := range m.Overwritten {
		data, err := os.ReadFile(filepath.Join(backupDir, "files", filepath.FromSlash(rel)))
		if err != nil {
			return fmt.Errorf("резервная копия %s: %w", rel, err)
		}
		target := filepath.Join(layout.Root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := writeFileAtomic(target, data, 0o644); err != nil {
			return err
		}
	}
	for _, rel := range m.Added {
		_ = os.Remove(filepath.Join(layout.Root, filepath.FromSlash(rel)))
	}
	// Пустые каталоги, оставшиеся от удалённых файлов (например lua\), убираем
	// с глубины вверх; непустые не трогаем.
	dirs := map[string]struct{}{}
	for _, rel := range m.Added {
		for d := path.Dir(rel); d != "." && d != ".." && d != "/"; d = path.Dir(d) {
			dirs[d] = struct{}{}
		}
	}
	for _, d := range slices.SortedFunc(maps.Keys(dirs), func(a, b string) int { return len(b) - len(a) }) {
		full := filepath.Join(layout.Root, filepath.FromSlash(d))
		if st, err := os.Stat(full); err == nil && st.IsDir() {
			_ = os.Remove(full)
		}
	}
	return nil
}

// applyArchive распаковывает zip (с общим корневым каталогом) поверх
// layout.Root, сохраняя защищённые пользовательские файлы и резервируя
// перезаписываемые. Возвращает каталог резервной копии и статистику.
func applyArchive(layout zapret.Layout, zipPath, from, to string) (stats archiveStats, err error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return stats, err
	}
	defer zr.Close()

	var prefix string
	safe := func(name string) string { return path.Clean(strings.ReplaceAll(name, "\\", "/")) }
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := strings.ReplaceAll(f.Name, "\\", "/")
		if i := strings.Index(name, "/"); i > 0 {
			prefix = name[:i+1]
		}
		break
	}
	if prefix != "" {
		for _, f := range zr.File {
			name := strings.ReplaceAll(f.Name, "\\", "/")
			if !strings.HasPrefix(name, prefix) {
				prefix = ""
				break
			}
		}
	}
	backupDir := filepath.Join(layout.Utils, "backups", "auto-update-"+sanitizePart(from)+"-"+time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(filepath.Join(backupDir, "files"), 0o755); err != nil {
		return stats, err
	}
	stats.BackupDir = backupDir
	m := Manifest{From: from, To: to, CreatedAt: time.Now().Format(time.RFC3339)}
	rootAbs, _ := filepath.Abs(layout.Root)

	// Манифест нужен и при сбое посреди наката: по нему rollback-update вернёт
	// файлы, которые успели замениться до ошибки.
	defer func() {
		if err == nil || len(m.Overwritten)+len(m.Added) == 0 {
			return
		}
		if saveErr := saveManifest(layout, backupDir, m); saveErr == nil {
			err = fmt.Errorf("%w; заменённые файлы можно вернуть командой zapretctl rollback-update", err)
		}
	}()

	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		rel := safe(strings.TrimPrefix(f.Name, prefix))
		if rel == "." || rel == "" {
			continue
		}
		if rel == ".." || strings.HasPrefix(rel, "../") || path.IsAbs(rel) {
			return stats, fmt.Errorf("небезопасный путь в архиве: %q", f.Name)
		}
		if protectedPath(rel) {
			stats.Skipped++
			continue
		}
		target := filepath.Join(layout.Root, filepath.FromSlash(rel))
		tAbs, _ := filepath.Abs(target)
		if r, rerr := filepath.Rel(rootAbs, tAbs); rerr != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			return stats, fmt.Errorf("путь вне каталога zapret: %q", rel)
		}
		rc, err := f.Open()
		if err != nil {
			return stats, err
		}
		data, err := io.ReadAll(io.LimitReader(rc, 256<<20+1))
		rc.Close()
		if err != nil {
			return stats, err
		}
		if len(data) > 256<<20 {
			return stats, fmt.Errorf("файл %s слишком большой", rel)
		}
		existed := false
		if st, serr := os.Stat(target); serr == nil && !st.IsDir() {
			old, rerr := os.ReadFile(target)
			if rerr != nil {
				return stats, rerr
			}
			if bytes.Equal(old, data) {
				// Файл не изменился — не трогаем его: загруженный драйвер
				// WinDivert64.sys (в релизах он один и тот же) заменить нельзя.
				continue
			}
			bp := filepath.Join(backupDir, "files", filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(bp), 0o755); err != nil {
				return stats, err
			}
			if err := os.WriteFile(bp, old, 0o644); err != nil {
				return stats, err
			}
			existed = true
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return stats, err
		}
		mode := f.Mode().Perm()
		if mode == 0 {
			mode = 0o644
		}
		if err := writeFileAtomic(target, data, mode); err != nil {
			return stats, err
		}
		if existed {
			m.Overwritten = append(m.Overwritten, rel)
		} else {
			m.Added = append(m.Added, rel)
		}
		stats.Copied++
	}
	if err := saveManifest(layout, backupDir, m); err != nil {
		return stats, err
	}
	return stats, nil
}

func saveManifest(layout zapret.Layout, backupDir string, m Manifest) error {
	mb, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(filepath.Join(backupDir, "manifest.json"), mb, 0o644); err != nil {
		return err
	}
	last, _ := json.Marshal(map[string]string{"backupDir": backupDir})
	return os.WriteFile(filepath.Join(layout.Utils, "backups", "last-update.json"), last, 0o644)
}

// protectedPath — файлы, которые автообновление не должно перезаписывать.
func protectedPath(rel string) bool {
	r := strings.ToLower(strings.TrimPrefix(path.Clean(rel), "./"))
	if r == "zapretctl" || strings.HasPrefix(r, "zapretctl/") || r == "zapretctl.json" {
		return true
	}
	for _, p := range []string{"utils/logs/", "utils/updates/", "utils/backups/", "utils/webview2/", "utils/test results/"} {
		if strings.HasPrefix(r, p) {
			return true
		}
	}
	switch r {
	case "lists/ipset-all.txt", "lists/ipset-all.txt.backup", "lists/ipset-auto-user.txt",
		"lists/auto-sites.json", "utils/game_filter.enabled", "utils/check_updates.enabled",
		"utils/hosts.update.txt":
		return true
	}
	if strings.HasPrefix(r, "lists/") && strings.HasSuffix(r, "-user.txt") {
		return true
	}
	return false
}

func sanitizePart(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

func writeFileAtomic(target string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".zapretctl-update-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	_ = os.Chmod(name, mode)
	if err := os.Rename(name, target); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
