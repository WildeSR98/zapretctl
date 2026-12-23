// Package settings хранит пользовательские настройки zapretctl в
// <корень zapret>\zapretctl.json. В отличие от localStorage в WebView2
// (data:-страница имеет opaque origin), файл переживает перезапуск.
package settings

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"zapretctl/internal/i18n"
	"zapretctl/internal/zapret"
)

const FileName = "zapretctl.json"

type Settings struct {
	Strategy           string  `json:"strategy"`
	AutoInstallUpdates bool    `json:"autoInstallUpdates"`
	Theme              string  `json:"theme"`
	Lang               string  `json:"lang"` // ru | en — язык окна
	TestInit           float64 `json:"testInit"`
	TestTimeout        float64 `json:"testTimeout"`
	TestWorkers        int     `json:"testWorkers"`
	SiteTimeout        float64 `json:"siteTimeout"`
	SiteAdd            bool    `json:"siteAdd"`
	StartHidden        bool    `json:"startHidden"`      // окно стартует свёрнутым в трей
	TestsRecommended   bool    `json:"testsRecommended"` // после обновления предложить тесты
}

func Default() Settings {
	return Settings{
		Strategy:           "general",
		AutoInstallUpdates: true,
		Theme:              "dark",
		Lang:               i18n.DefaultLang(),
		TestInit:           5,
		TestTimeout:        5,
		TestWorkers:        8,
		SiteTimeout:        10,
		SiteAdd:            true,
	}
}

func Path(layout zapret.Layout) string { return filepath.Join(layout.Root, FileName) }

// Load читает настройки; отсутствие файла — не ошибка (возвращаются значения
// по умолчанию). Недостающие поля в существующем файле тоже берутся из Default.
func Load(layout zapret.Layout) (Settings, error) {
	s := Default()
	data, err := os.ReadFile(Path(layout))
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return s, err
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if err := json.Unmarshal(data, &s); err != nil {
		return Default(), fmt.Errorf("разбор %s: %w", FileName, err)
	}
	s.Normalize()
	return s, nil
}

func Save(layout zapret.Layout, s Settings) error {
	s.Normalize()
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(layout.Root, ".zapretctl-settings-*.tmp")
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
	_ = os.Chmod(name, 0o644)
	if err := os.Rename(name, Path(layout)); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

func (s *Settings) Normalize() {
	s.Strategy = strings.TrimSpace(s.Strategy)
	if s.Theme != "light" {
		s.Theme = "dark"
	}
	if s.Lang != "ru" && s.Lang != "en" {
		s.Lang = i18n.DefaultLang()
	}
	if s.TestInit < 1 || s.TestInit > 60 {
		s.TestInit = 5
	}
	if s.TestTimeout < 1 || s.TestTimeout > 60 {
		s.TestTimeout = 5
	}
	if s.TestWorkers < 1 || s.TestWorkers > 64 {
		s.TestWorkers = 8
	}
	if s.SiteTimeout < 1 || s.SiteTimeout > 60 {
		s.SiteTimeout = 10
	}
}
