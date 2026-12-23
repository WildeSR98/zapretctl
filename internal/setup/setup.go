// Package setup готовит zapretctl к первому запуску: скачивает дистрибутив
// Flowseal в выбранную папку и переносит файлы программы в постоянное место.
package setup

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"zapretctl/internal/fileutil"
	"zapretctl/internal/update"
	"zapretctl/internal/winproc"
	"zapretctl/internal/zapret"
)

// ExeNames — файлы программы так, как они лежат в релизе.
var ExeNames = []string{"zapretctl.exe", "zapretctl-gui.exe"}

// exeDir — каталог запущенного exe; обёртка, чтобы тесты её подменяли.
var exeDir = func() (string, error) {
	exe, err := os.Executable()
	return filepath.Dir(exe), err
}

// HomeEnv — переменная, переопределяющая каталог файлов программы; нужна
// тестам и переносимым установкам.
const HomeEnv = "ZAPRETCTL_HOME"

// HomeDir — каталог, где живут файлы программы после настройки:
// %ProgramData%\zapretctl (или ZAPRETCTL_HOME).
func HomeDir() string {
	if v := os.Getenv(HomeEnv); v != "" {
		return v
	}
	programData := os.Getenv("ProgramData")
	if programData == "" {
		programData = `C:\ProgramData`
	}
	return filepath.Join(programData, "zapretctl")
}

// DefaultRoot — предлагаемая папка дистрибутива.
func DefaultRoot() string {
	return filepath.Join(HomeDir(), "zapret")
}

// MovesExes сообщает, переносятся ли файлы программы в HomeDir (иначе exe уже
// лежит там).
func MovesExes() bool {
	dir, err := exeDir()
	return err == nil && !samePath(dir, HomeDir())
}

// Info — итог настройки: где дистрибутив и файлы программы.
type Info struct {
	Root string `json:"root"` // каталог дистрибутива
	Home string `json:"home"` // каталог файлов программы
	// MovingExes — файлы программы переносятся в Home (иначе они уже там).
	MovingExes bool   `json:"movingExes"`
	Tag        string `json:"tag"` // версия установленного дистрибутива
	Shortcut   string `json:"shortcut"`
}

// Plan описывает установку: папку дистрибутива root (пусто — по умолчанию)
// и каталог файлов программы.
func Plan(root string) (Info, error) {
	info := Info{Root: DefaultRoot(), Home: HomeDir()}
	root = strings.TrimSpace(root)
	if root == "" {
		return info, nil
	}
	abs, err := filepath.Abs(root)
	if err != nil || !filepath.IsAbs(root) {
		return info, fmt.Errorf("папка %q не похожа на путь", root)
	}
	info.Root = abs
	return info, nil
}

// Install скачивает последний релиз дистрибутива и распаковывает его в root
// (папка должна быть пустой), переносит zapretctl.exe и zapretctl-gui.exe в
// HomeDir и создаёт ярлык в меню «Пуск» текущего пользователя. Вызвавший
// процесс может продолжать работать: запущенный exe переносится переименованием.
func Install(ctx context.Context, root string, logf func(string, ...any), progress func(done, total int64)) (Info, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	info, err := Plan(root)
	if err != nil {
		return info, err
	}
	dir, err := exeDir()
	if err != nil {
		return info, err
	}
	info.MovingExes = !samePath(dir, info.Home)
	if entries, _ := os.ReadDir(info.Root); len(entries) > 0 {
		return info, fmt.Errorf("папка %s не пуста — выберите пустую папку", info.Root)
	}
	if err := os.MkdirAll(info.Root, 0o755); err != nil {
		return info, fmt.Errorf("создание %s: %w", info.Root, err)
	}

	logf("Скачиваю последний релиз zapret-discord-youtube…")
	tmp, err := os.MkdirTemp("", "zapretctl-setup-")
	if err != nil {
		return info, err
	}
	defer os.RemoveAll(tmp)
	archive, err := update.DownloadLatestTo(ctx, tmp, progress)
	if err != nil {
		return info, err
	}
	info.Tag = archive.Tag
	logf("Архив %s скачан, SHA-256 сверен с digest GitHub.", filepath.Base(archive.Path))

	count, err := extractDistro(archive.Path, info.Root)
	if err != nil {
		return info, err
	}
	logf("Распаковано файлов: %d → %s", count, info.Root)
	layout, err := zapret.FindRoot(info.Root)
	if err != nil {
		return info, fmt.Errorf("в скачанном релизе нет bin\\winws.exe: %w", err)
	}
	if err := layout.EnsureUserLists(); err != nil {
		return info, err
	}

	if info.MovingExes {
		if err := moveExes(dir, info.Home); err != nil {
			return info, err
		}
		logf("Файлы программы перенесены в %s", info.Home)
	}
	if err := os.WriteFile(filepath.Join(info.Home, zapret.RootFile), []byte(info.Root+"\r\n"), 0o644); err != nil {
		return info, fmt.Errorf("запись %s: %w", zapret.RootFile, err)
	}

	// Ярлык — удобство, а не условие работы: ошибка не мешает установке.
	target, args := shortcutTarget(info.Home)
	if info.Shortcut, err = createShortcut(target, args); err != nil {
		logf("Ярлык в меню «Пуск» не создан: %v", err)
	}
	return info, nil
}

// LaunchExe возвращает exe и аргументы, которыми перезапускается окно после
// настройки.
func LaunchExe(info Info) (string, []string) {
	return shortcutTarget(info.Home)
}

// shortcutTarget возвращает exe и аргументы для запуска окна из каталога dir:
// GUI-сборка, а если её нет — консольная с командой gui.
func shortcutTarget(dir string) (string, []string) {
	guiExe := filepath.Join(dir, ExeNames[1])
	if _, err := os.Stat(guiExe); err == nil {
		return guiExe, nil
	}
	return filepath.Join(dir, ExeNames[0]), []string{"gui"}
}

func samePath(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	return errA == nil && errB == nil && strings.EqualFold(absA, absB)
}

// moveExes переносит файлы программы из src в dst. На другом диске переименовать
// нельзя — запущенный exe копируется, а прежний остаётся в своей папке.
func moveExes(src, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return fmt.Errorf("создание %s: %w", dst, err)
	}
	for _, name := range ExeNames {
		from := filepath.Join(src, name)
		if _, err := os.Stat(from); err != nil {
			continue
		}
		to := filepath.Join(dst, name)
		_ = os.Remove(to)
		if err := os.Rename(from, to); err != nil {
			data, rerr := os.ReadFile(from)
			if rerr != nil {
				return rerr
			}
			if err := fileutil.WriteAtomic(to, data, 0o755); err != nil {
				return fmt.Errorf("перенос %s в %s: %w (закройте запущенные копии zapretctl)", name, dst, err)
			}
		}
	}
	return nil
}

// archivePrefix возвращает общий каталог верхнего уровня в архиве релиза
// ("zapret-discord-youtube-2.0.0/") или "", если файлы лежат в корне.
func archivePrefix(files []*zip.File) string {
	prefix := ""
	for _, f := range files {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		if f.FileInfo().IsDir() {
			continue
		}
		if i := strings.Index(name, "/"); i > 0 {
			prefix = name[:i+1]
		}
		break
	}
	if prefix == "" {
		return ""
	}
	for _, f := range files {
		if !strings.HasPrefix(strings.ReplaceAll(f.Name, "\\", "/"), prefix) {
			return ""
		}
	}
	return prefix
}

// extractDistro распаковывает архив релиза в dest, снимая общий каталог
// верхнего уровня.
func extractDistro(archive, dest string) (int, error) {
	r, err := zip.OpenReader(archive)
	if err != nil {
		return 0, fmt.Errorf("архив %s: %w", archive, err)
	}
	defer r.Close()
	prefix := archivePrefix(r.File)
	count := 0
	for _, f := range r.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		if !strings.HasPrefix(name, prefix) {
			return count, fmt.Errorf("архив %s: неожиданный путь %q", archive, f.Name)
		}
		rel := strings.TrimPrefix(name, prefix)
		if rel == "" || f.FileInfo().IsDir() {
			continue
		}
		if err := safeRel(rel); err != nil {
			return count, fmt.Errorf("архив %s: %q: %w", archive, f.Name, err)
		}
		src, err := f.Open()
		if err != nil {
			return count, err
		}
		data, err := io.ReadAll(src)
		src.Close()
		if err != nil {
			return count, err
		}
		if err := fileutil.WriteAtomic(filepath.Join(dest, filepath.FromSlash(rel)), data, 0o755); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// safeRel отвергает пути, выводящие за пределы каталога распаковки.
func safeRel(rel string) error {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, ":") {
		return errors.New("недопустимый путь")
	}
	for _, part := range strings.Split(rel, "/") {
		if part == ".." {
			return errors.New("выход за пределы каталога")
		}
	}
	return nil
}

// createShortcut создаёт ярлык в меню «Пуск» текущего пользователя через
// WScript.Shell: своей библиотеки для .lnk в Go нет.
func createShortcut(exe string, args []string) (string, error) {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return "", errors.New("не найден каталог APPDATA")
	}
	lnk := filepath.Join(appData, `Microsoft\Windows\Start Menu\Programs`, "zapretctl.lnk")
	if err := os.MkdirAll(filepath.Dir(lnk), 0o755); err != nil {
		return "", err
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	script := fmt.Sprintf(
		"$s=(New-Object -ComObject WScript.Shell).CreateShortcut(%s); $s.TargetPath=%s; $s.Arguments=%s; $s.WorkingDirectory=%s; $s.IconLocation=%s; $s.Save()",
		quote(lnk), quote(exe), quote(strings.Join(args, " ")), quote(filepath.Dir(exe)), quote(exe+",0"),
	)
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	if out, err := winproc.Hide(cmd).CombinedOutput(); err != nil {
		return "", fmt.Errorf("%w: %s", err, bytes.TrimSpace(out))
	}
	return lnk, nil
}
