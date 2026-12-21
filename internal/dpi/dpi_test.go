package dpi

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestLiveSuite обращается к сети и запускается только явно:
// ZAPRETCTL_LIVE_DPI=1 go test ./internal/dpi -run TestLiveSuite -v
func TestLiveSuite(t *testing.T) {
	if os.Getenv("ZAPRETCTL_LIVE_DPI") != "1" {
		t.Skip("живой тест DPI: задайте ZAPRETCTL_LIVE_DPI=1")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	servers, err := FetchSuite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("целей в suite: %d, первая: %+v", len(servers), servers[0])

	results := CheckAll(context.Background(), servers[:1], 5*time.Second, 1)
	if len(results) != 1 || len(results[0].Cases) != 3 {
		t.Fatalf("неожиданный результат: %+v", results)
	}
	for _, c := range results[0].Cases {
		t.Logf("%s: status=%s code=%s up=%d down=%d elapsed=%s detail=%s", c.Label, c.Status, c.Code, c.UpBytes, c.DownBytes, c.Elapsed, c.Detail)
	}
}
