package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zapretctl/internal/zapret"
)

// TestDownloadLatestDigest: архив ставится на место прежнего только после
// сверки SHA-256; без digest от GitHub обновление отклоняется.
func TestDownloadLatestDigest(t *testing.T) {
	const payload = "zip-bytes"
	sum := sha256.Sum256([]byte(payload))
	hexSum := hex.EncodeToString(sum[:])
	digest := ""

	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/asset.zip", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(payload))
	})
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "9.9.9",
			"assets": []map[string]any{{
				"name":                 "zapret-discord-youtube-9.9.9.zip",
				"size":                 len(payload),
				"browser_download_url": srv.URL + "/asset.zip",
				"digest":               digest,
			}},
		})
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()

	oldAPI := releaseAPIURL
	releaseAPIURL = srv.URL + "/releases/latest"
	defer func() { releaseAPIURL = oldAPI }()

	layout := zapret.Layout{Utils: t.TempDir()}
	dst := filepath.Join(layout.Utils, "updates", "zapret-discord-youtube-9.9.9.zip")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	const previous = "previous good archive"
	if err := os.WriteFile(dst, []byte(previous), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ name, digest, wantErr string }{
		{"нет digest", "", "digest"},
		{"не совпадает", "sha256:" + strings.Repeat("0", 64), "не совпадает"},
	} {
		digest = c.digest
		_, err := DownloadLatest(context.Background(), layout, nil)
		if err == nil || !strings.Contains(err.Error(), c.wantErr) {
			t.Errorf("%s: ожидалась ошибка с %q, получено %v", c.name, c.wantErr, err)
		}
		if got, _ := os.ReadFile(dst); string(got) != previous {
			t.Errorf("%s: прежний архив затёрт: %q", c.name, got)
		}
	}

	digest = "sha256:" + hexSum
	res, err := DownloadLatest(context.Background(), layout, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.SHA256 != hexSum || res.Tag != "9.9.9" {
		t.Errorf("результат: %+v", res)
	}
	if got, _ := os.ReadFile(dst); string(got) != payload {
		t.Errorf("архив не записан: %q", got)
	}
}
