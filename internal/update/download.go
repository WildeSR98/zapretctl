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

// releaseAPIURL — адрес GitHub API; переменная, чтобы тесты подставляли свой
// сервер.
var releaseAPIURL = "https://api.github.com/repos/Flowseal/zapret-discord-youtube/releases/latest"

type releaseAsset struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	URL    string `json:"browser_download_url"`
	Digest string `json:"digest"`
}

type releaseResponse struct {
	TagName string         `json:"tag_name"`
	Assets  []releaseAsset `json:"assets"`
}

// DownloadResult — итог скачивания архива обновления.
type DownloadResult struct {
	Tag    string `json:"tag"`
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// DownloadLatest скачивает zip-архив последнего релиза в utils\updates
// (рядом сохраняется .sha256). Установку/распаковку не выполняет — это
// осознанно ручной шаг, чтобы не затереть работающую сборку.
func DownloadLatest(ctx context.Context, layout zapret.Layout, progress func(downloaded, total int64)) (DownloadResult, error) {
	var res DownloadResult
	apiReq, err := http.NewRequestWithContext(ctx, http.MethodGet, releaseAPIURL, nil)
	if err != nil {
		return res, err
	}
	apiReq.Header.Set("Accept", "application/vnd.github+json")
	apiReq.Header.Set("User-Agent", "zapretctl")
	apiClient := &http.Client{Timeout: 30 * time.Second}
	resp, err := apiClient.Do(apiReq)
	if err != nil {
		return res, fmt.Errorf("GitHub API: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return res, fmt.Errorf("GitHub API: %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	var rel releaseResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&rel); err != nil {
		return res, fmt.Errorf("разбор ответа GitHub API: %w", err)
	}
	rel.TagName = strings.TrimSpace(rel.TagName)
	if rel.TagName == "" || strings.ContainsAny(rel.TagName, `/\`) {
		return res, fmt.Errorf("GitHub API: неожиданный тег релиза %q", rel.TagName)
	}
	var asset *releaseAsset
	for i := range rel.Assets {
		a := &rel.Assets[i]
		if strings.HasSuffix(strings.ToLower(a.Name), ".zip") && strings.Contains(strings.ToLower(a.Name), "zapret-discord-youtube") {
			asset = a
			break
		}
	}
	if asset == nil || asset.URL == "" {
		return res, fmt.Errorf("в релизе %s не найден zip-архив", rel.TagName)
	}

	dir := filepath.Join(layout.Utils, "updates")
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
	// Архив проверяется до того, как займёт место прежнего. Без digest из
	// GitHub целостность не подтвердить — обновление отклоняется.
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
