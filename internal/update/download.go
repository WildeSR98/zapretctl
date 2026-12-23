package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"zapretctl/internal/zapret"
)

// ReleaseAPIURL — последний релиз дистрибутива через GitHub API; переменная,
// чтобы тесты других пакетов подставляли свой сервер.
var ReleaseAPIURL = "https://api.github.com/repos/Flowseal/zapret-discord-youtube/releases/latest"

// ReleaseAsset — файл релиза на GitHub.
type ReleaseAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

// ReleaseInfo — последний релиз, как его описывает GitHub API.
type ReleaseInfo struct {
	TagName string         `json:"tag_name"`
	Assets  []ReleaseAsset `json:"assets"`
}

// DownloadResult — итог скачивания архива обновления.
type DownloadResult struct {
	Tag    string `json:"tag"`
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// FetchRelease запрашивает у GitHub API последний релиз репозитория.
func FetchRelease(ctx context.Context, apiURL string) (ReleaseInfo, error) {
	var rel ReleaseInfo
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return rel, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "zapretctl")
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return rel, fmt.Errorf("GitHub API: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return rel, fmt.Errorf("GitHub API: %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&rel); err != nil {
		return rel, fmt.Errorf("разбор ответа GitHub API: %w", err)
	}
	rel.TagName = strings.TrimSpace(rel.TagName)
	if rel.TagName == "" || strings.ContainsAny(rel.TagName, `/\`) {
		return rel, fmt.Errorf("GitHub API: неожиданный тег релиза %q", rel.TagName)
	}
	return rel, nil
}

// DownloadAsset скачивает в dir первый файл релиза, подходящий под match.
// Архив проверяется по SHA-256 до того, как займёт место прежнего: без digest
// из GitHub целостность не подтвердить — скачивание отклоняется.
func DownloadAsset(ctx context.Context, rel ReleaseInfo, match func(name string) bool, dir string, progress func(downloaded, total int64)) (DownloadResult, error) {
	var res DownloadResult
	var asset *ReleaseAsset
	for i := range rel.Assets {
		if match(rel.Assets[i].Name) {
			asset = &rel.Assets[i]
			break
		}
	}
	if asset == nil || asset.URL == "" {
		return res, fmt.Errorf("в релизе %s не найден нужный архив", rel.TagName)
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return res, err
	}
	dst := filepath.Join(dir, filepath.Base(asset.Name))
	tmp, err := os.CreateTemp(dir, "download-*.part")
	if err != nil {
		return res, err
	}
	tmpName := tmp.Name()
	defer func() {
		if tmpName != "" {
			_ = os.Remove(tmpName)
		}
	}()

	getReq, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.URL, nil)
	if err != nil {
		tmp.Close()
		return res, err
	}
	getReq.Header.Set("User-Agent", "zapretctl")
	getClient := &http.Client{}
	dl, err := getClient.Do(getReq)
	if err != nil {
		tmp.Close()
		return res, fmt.Errorf("скачивание архива: %w", err)
	}
	defer dl.Body.Close()
	if dl.StatusCode != http.StatusOK {
		tmp.Close()
		return res, fmt.Errorf("скачивание архива: %s", dl.Status)
	}
	total := dl.ContentLength
	if total <= 0 {
		total = asset.Size
	}
	h := sha256.New()
	buf := make([]byte, 32<<10)
	var done int64
	for {
		n, rerr := dl.Body.Read(buf)
		if n > 0 {
			if _, werr := tmp.Write(buf[:n]); werr != nil {
				tmp.Close()
				return res, werr
			}
			h.Write(buf[:n])
			done += int64(n)
			if progress != nil {
				progress(done, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			tmp.Close()
			return res, fmt.Errorf("скачивание архива: %w", rerr)
		}
	}
	if err := tmp.Close(); err != nil {
		return res, err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if asset.Digest == "" {
		return res, fmt.Errorf("GitHub не вернул digest архива %s — обновление отклонено: целостность архива не проверить", asset.Name)
	}
	want := strings.ToLower(asset.Digest)
	if !strings.HasPrefix(want, "sha256:") || strings.TrimPrefix(want, "sha256:") != sum {
		return res, fmt.Errorf("SHA-256 архива не совпадает с digest из GitHub API (получено %s)", sum)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return res, err
	}
	tmpName = "" // файл переименован — не удалять
	if err := os.WriteFile(dst+".sha256", []byte(sum+"  "+filepath.Base(dst)+"\n"), 0o644); err != nil {
		return res, err
	}
	return DownloadResult{Tag: rel.TagName, Path: dst, Size: done, SHA256: sum}, nil
}

// DownloadLatest скачивает zip-архив последнего релиза дистрибутива в
// utils\updates (рядом сохраняется .sha256). Установку/распаковку не
// выполняет — это осознанно ручной шаг, чтобы не затереть работающую сборку.
func DownloadLatest(ctx context.Context, layout zapret.Layout, progress func(downloaded, total int64)) (DownloadResult, error) {
	return DownloadLatestTo(ctx, filepath.Join(layout.Utils, "updates"), progress)
}

// DownloadLatestTo скачивает zip-архив последнего релиза дистрибутива в dir.
func DownloadLatestTo(ctx context.Context, dir string, progress func(downloaded, total int64)) (DownloadResult, error) {
	rel, err := FetchRelease(ctx, ReleaseAPIURL)
	if err != nil {
		return DownloadResult{}, err
	}
	isDistroZip := func(name string) bool {
		name = strings.ToLower(name)
		return strings.HasSuffix(name, ".zip") && strings.Contains(name, "zapret-discord-youtube")
	}
	return DownloadAsset(ctx, rel, isDistroZip, dir, progress)
}
