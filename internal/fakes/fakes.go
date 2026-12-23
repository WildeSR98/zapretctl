// Package fakes работает с заготовками пакетов (*.bin) в bin\: какая из них
// подставляется вместо ACTIVE_DISCORD_UDP.bin и ACTIVE_GAME_UDP.bin — то же,
// что «Replace Active Fakes» в service.bat.
package fakes

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"zapretctl/internal/fileutil"
)

// Kind — какая из активных заготовок заменяется.
type Kind string

const (
	Discord Kind = "discord" // ACTIVE_DISCORD_UDP.bin
	Game    Kind = "game"    // ACTIVE_GAME_UDP.bin
)

// Names — человекочитаемые названия для kind.
var Names = map[Kind]string{
	Discord: "Discord UDP",
	Game:    "Game Filter UDP",
}

var activeFiles = map[Kind]string{
	Discord: "ACTIVE_DISCORD_UDP.bin",
	Game:    "ACTIVE_GAME_UDP.bin",
}

// File — заготовка из bin\ (все *.bin, кроме ACTIVE_*).
type File struct {
	Name   string `json:"name"` // без расширения
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Info — заготовки каталога bin и то, какая из них сейчас активна для Discord
// и для Game Filter (пусто — активный файл не совпадает ни с одной по SHA-256).
type Info struct {
	Files  []File          `json:"files"`
	Active map[Kind]string `json:"active"`
}

// List читает заготовки из binDir в порядке имён и находит активные.
func List(binDir string) (Info, error) {
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return Info{}, fmt.Errorf("чтение %s: %w", binDir, err)
	}
	info := Info{Active: map[Kind]string{}}
	byHash := map[string]string{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.EqualFold(filepath.Ext(name), ".bin") ||
			(len(name) >= 7 && strings.EqualFold(name[:7], "ACTIVE_")) {
			continue
		}
		sum, size, err := hashFile(filepath.Join(binDir, name))
		if err != nil {
			return Info{}, err
		}
		base := strings.TrimSuffix(name, filepath.Ext(name))
		info.Files = append(info.Files, File{Name: base, Size: size, SHA256: sum})
		byHash[sum] = base
	}
	for kind, active := range activeFiles {
		if sum, _, err := hashFile(filepath.Join(binDir, active)); err == nil {
			info.Active[kind] = byHash[sum]
		}
	}
	return info, nil
}

// Set заменяет активную заготовку kind файлом name — имя без расширения или
// с ним — и возвращает имя заготовки из списка. После замены запущенный
// winws.exe нужно перезапустить.
func Set(binDir string, kind Kind, name string) (string, error) {
	active, ok := activeFiles[kind]
	if !ok {
		return "", fmt.Errorf("неизвестный тип заготовки %q (допустимо: discord, game)", kind)
	}
	info, err := List(binDir)
	if err != nil {
		return "", err
	}
	want := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".bin")
	for _, f := range info.Files {
		if strings.ToLower(f.Name) != want {
			continue
		}
		data, err := os.ReadFile(filepath.Join(binDir, f.Name+".bin"))
		if err != nil {
			return "", err
		}
		if err := fileutil.WriteAtomic(filepath.Join(binDir, active), data, 0o644); err != nil {
			return "", fmt.Errorf("замена %s: %w (остановите zapret и повторите)", active, err)
		}
		return f.Name, nil
	}
	return "", fmt.Errorf("заготовка %q не найдена в %s", name, binDir)
}

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), size, nil
}
