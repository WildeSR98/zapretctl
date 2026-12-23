// Package appupdate обновляет сам zapretctl до последнего релиза на GitHub
// и возвращает прежнюю версию из резервной копии.
package appupdate

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"zapretctl/internal/fileutil"
	"zapretctl/internal/update"
	"zapretctl/internal/zapret"
)

const (
	// ReleasesURL — страница релизов zapretctl.
	ReleasesURL = "https://github.com/WildeSR98/zapretctl/releases"

	// backupDirName — папка с прежней версией внутри utils\backups.
	backupDirName = "zapretctl"
)

// releaseAPIURL — последний релиз zapretctl; переменная, чтобы тесты
// подставляли свой сервер.
var releaseAPIURL = "https://api.github.com/repos/WildeSR98/zapretctl/releases/latest"

// exeNames — файлы программы так, как они лежат в релизе.
var exeNames = []string{"zapretctl.exe", "zapretctl-gui.exe"}

var (
	// ErrAlreadyLatest — установленная версия не старше последнего релиза.
	ErrAlreadyLatest = errors.New("установлена последняя версия zapretctl")
	// ErrNoBackup — резервной копии прежней версии нет.
	ErrNoBackup = errors.New("резервная копия прежней версии zapretctl не найдена")

	// exeDir и runVersion — обёртки над системой, чтобы тесты их подменяли.
	exeDir     = func() (string, error) { exe, err := os.Executable(); return filepath.Dir(exe), err }
	runVersion = func(exe string) (string, error) {
		out, err := exec.Command(exe, "version").Output()
		return strings.TrimSpace(string(out)), err
	}
)

// Info — последний релиз zapretctl на GitHub.
type Info struct {
	Version string `json:"version"` // без «v»
	Tag     string `json:"tag"`
}

// Status — состояние самообновления для интерфейса.
type Status struct {
	Local       string `json:"local"`
	Latest      string `json:"latest"`
	Available   bool   `json:"available"`
	CheckedAt   string `json:"checkedAt"`
	Error       string `json:"error"`
	CanRollback bool   `json:"canRollback"`
}

// Result — итог обновления или отката zapretctl.
type Result struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Backup string `json:"backup"`
}

// CheckLatest спрашивает GitHub API о последнем релизе zapretctl.
func CheckLatest(ctx context.Context) (Info, error) {
	info, _, err := fetchLatest(ctx)
	return info, err
}

func fetchLatest(ctx context.Context) (Info, update.ReleaseInfo, error) {
	rel, err := update.FetchRelease(ctx, releaseAPIURL)
	if err != nil {
		return Info{}, rel, err
	}
	version, err := parseVersion(strings.TrimPrefix(rel.TagName, "v"))
	if err != nil {
		return Info{}, rel, fmt.Errorf("релиз %q: %w", rel.TagName, err)
	}
	return Info{Version: version, Tag: rel.TagName}, rel, nil
}

// IsNewer сообщает, новее ли версия latest, чем current (обе — X.Y.Z).
func IsNewer(latest, current string) (bool, error) {
	l, err := versionTuple(latest)
	if err != nil {
		return false, err
	}
	c, err := versionTuple(current)
	if err != nil {
		return false, err
	}
	for i := range l {
		if l[i] != c[i] {
			return l[i] > c[i], nil
		}
	}
	return false, nil
}

func parseVersion(s string) (string, error) {
	if _, err := versionTuple(s); err != nil {
		return "", err
	}
	return s, nil
}

func versionTuple(s string) ([3]int, error) {
	var v [3]int
	parts := strings.Split(s, ".")
	if len(parts) != len(v) {
		return v, fmt.Errorf("версия %q не в формате X.Y.Z", s)
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || (len(p) > 1 && p[0] == '0') {
			return v, fmt.Errorf("версия %q не в формате X.Y.Z", s)
		}
		v[i] = n
	}
	return v, nil
}

// Install скачивает последний релиз и заменяет им файлы программы в каталоге
// запущенного exe. Запущенный образ Windows нельзя перезаписать, но можно
// переименовать: работающие копии остаются под именами *.old.exe и
// завершаются сами. Служба и движок не перезапускаются — новая версия
// вступает в силу при следующем запуске. Прежняя версия сохраняется в
// utils\backups\zapretctl, её возвращает Rollback.
func Install(ctx context.Context, layout zapret.Layout, current string, logf func(string, ...any)) (Result, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	dir, err := exeDir()
	if err != nil {
		return Result{}, err
	}
	info, rel, err := fetchLatest(ctx)
	if err != nil {
		return Result{}, err
	}
	newer, err := IsNewer(info.Version, current)
	if err != nil {
		return Result{}, err
	}
	if !newer {
		return Result{From: current, To: current}, ErrAlreadyLatest
	}

	logf("Доступна версия %s (установлена %s). Скачиваю и проверяю архив…", info.Version, current)
	archive, err := update.DownloadAsset(ctx, rel, isAppZip, filepath.Join(layout.Utils, "updates"), nil)
	if err != nil {
		return Result{}, err
	}
	logf("Архив %s скачан, SHA-256 совпадает с digest GitHub.", filepath.Base(archive.Path))

	stage := filepath.Join(layout.Utils, "updates", "zapretctl-"+info.Version)
	defer os.RemoveAll(stage)
	if err := extractExes(archive.Path, stage); err != nil {
		return Result{}, err
	}
	// Скачанный exe должен сообщать именно ту версию, что в теге релиза.
	got, err := runVersion(filepath.Join(stage, "zapretctl.exe"))
	if err != nil {
		return Result{}, fmt.Errorf("проверка скачанного zapretctl.exe: %w", err)
	}
	if got != "zapretctl "+info.Version {
		return Result{}, fmt.Errorf("скачанный zapretctl.exe сообщает версию %q, ожидалось %q", got, info.Version)
	}
	res, err := installFrom(layout, dir, stage, current, info.Version)
	if err != nil {
		return res, err
	}
	logf("zapretctl обновлён: %s → %s. Прежняя версия сохранена: %s", res.From, res.To, res.Backup)
	return res, nil
}

// Rollback возвращает прежнюю версию из резервной копии, сделанной Install;
// текущая версия занимает её место — повторный откат вернёт её обратно.
func Rollback(layout zapret.Layout, current string, logf func(string, ...any)) (Result, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	dir, err := exeDir()
	if err != nil {
		return Result{}, err
	}
	backup := backupDir(layout)
	if _, err := os.Stat(filepath.Join(backup, "zapretctl.exe")); err != nil {
		return Result{}, ErrNoBackup
	}
	stored, err := os.ReadFile(filepath.Join(backup, "version.txt"))
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrNoBackup, err)
	}
	previous := strings.TrimSpace(string(stored))
	if previous == "" {
		return Result{}, fmt.Errorf("%w: version.txt пуст", ErrNoBackup)
	}
	// Копия переписывается во время установки, поэтому восстанавливаем из другой папки.
	stage := filepath.Join(layout.Utils, "updates", "zapretctl-rollback")
	defer os.RemoveAll(stage)
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return Result{}, err
	}
	for _, name := range exeNames {
		if data, err := os.ReadFile(filepath.Join(backup, name)); err == nil {
			if err := os.WriteFile(filepath.Join(stage, name), data, 0o755); err != nil {
				return Result{}, err
			}
		}
	}
	logf("Возвращаю версию %s (установлена %s).", previous, current)
	res, err := installFrom(layout, dir, stage, current, previous)
	if err != nil {
		return res, err
	}
	logf("zapretctl возвращён к версии %s.", res.To)
	return res, nil
}

// CanRollback сообщает, есть ли резервная копия прежней версии.
func CanRollback(layout zapret.Layout) bool {
	_, err := os.Stat(filepath.Join(backupDir(layout), "zapretctl.exe"))
	return err == nil
}

// CleanOld удаляет *.old.exe, оставшиеся от прошлых замен. Файлы, которые всё
// ещё выполняются (например, служба, не перезапускавшаяся с тех пор),
// удалить нельзя — они будут убраны в следующий раз.
func CleanOld() {
	dir, err := exeDir()
	if err != nil {
		return
	}
	cleanOld(dir)
}

func cleanOld(dir string) {
	old, _ := filepath.Glob(filepath.Join(dir, "*.old*.exe"))
	for _, path := range old {
		_ = os.Remove(path)
	}
}

func backupDir(layout zapret.Layout) string {
	return filepath.Join(layout.Utils, "backups", backupDirName)
}

func isAppZip(name string) bool {
	name = strings.ToLower(name)
	return strings.HasPrefix(name, "zapretctl-") && strings.HasSuffix(name, "-windows-amd64.zip")
}

// extractExes распаковывает из архива релиза файлы программы в dir.
func extractExes(archive, dir string) error {
	r, err := zip.OpenReader(archive)
	if err != nil {
		return fmt.Errorf("архив %s: %w", archive, err)
	}
	defer r.Close()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	found := map[string]bool{}
	for _, f := range r.File {
		name := filepath.Base(f.Name)
		if f.FileInfo().IsDir() || name != filepath.ToSlash(f.Name) || !isExeName(name) {
			continue
		}
		if err := writeZipFile(f, filepath.Join(dir, name)); err != nil {
			return err
		}
		found[name] = true
	}
	if !found["zapretctl.exe"] {
		return fmt.Errorf("в архиве %s нет zapretctl.exe", filepath.Base(archive))
	}
	return nil
}

func isExeName(name string) bool {
	for _, n := range exeNames {
		if strings.EqualFold(name, n) {
			return true
		}
	}
	return false
}

func writeZipFile(f *zip.File, dst string) error {
	src, err := f.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	data, err := io.ReadAll(src)
	if err != nil {
		return err
	}
	return fileutil.WriteAtomic(dst, data, 0o755)
}

// installFrom заменяет файлы программы в exeDir файлами из srcDir, а прежние
// копирует в резервную копию вместе с номером версии from.
func installFrom(layout zapret.Layout, exeDir, srcDir, from, to string) (Result, error) {
	res := Result{From: from, To: to, Backup: backupDir(layout)}
	backup := res.Backup
	if err := os.RemoveAll(backup); err != nil {
		return res, err
	}
	if err := os.MkdirAll(backup, 0o755); err != nil {
		return res, err
	}
	for _, name := range exeNames {
		data, err := os.ReadFile(filepath.Join(exeDir, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return res, err
		}
		if err := os.WriteFile(filepath.Join(backup, name), data, 0o755); err != nil {
			return res, err
		}
	}
	if err := os.WriteFile(filepath.Join(backup, "version.txt"), []byte(from+"\n"), 0o644); err != nil {
		return res, err
	}

	for _, name := range exeNames {
		src := filepath.Join(srcDir, name)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if err := replaceFile(filepath.Join(exeDir, name), src); err != nil {
			return res, err
		}
	}
	cleanOld(exeDir)
	return res, nil
}

// replaceFile ставит src на место dst. Запущенный exe удалить нельзя, но можно
// переименовать — он остаётся под именем *.old.exe, пока работает.
func replaceFile(dst, src string) error {
	if err := os.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
		old := strings.TrimSuffix(dst, ".exe") + ".old.exe"
		if os.Rename(dst, old) != nil {
			// Прежний *.old.exe ещё выполняется (службой, запущенной до
			// прошлого обновления) — оставляем и его.
			old = strings.TrimSuffix(dst, ".exe") + ".old-" + time.Now().Format("20060102-150405") + ".exe"
			if err := os.Rename(dst, old); err != nil {
				return fmt.Errorf("замена %s: %w", dst, err)
			}
		}
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return fileutil.WriteAtomic(dst, data, 0o755)
}
