package main

import (
	"strings"
	"testing"
)

// TestGUIPageCSP: исполнить скрипт может только страница zapretctl — у
// каждого <script> одноразовый nonce из CSP. Инлайн-обработчиков вида
// onclick=… в разметке нет: nonce их не покрывает, CSP их запретил бы.
func TestGUIPageCSP(t *testing.T) {
	nonces := map[string]bool{}
	for i := 0; i < 2; i++ {
		html := guiPageHTML()
		const lead = "script-src 'nonce-"
		start := strings.Index(html, lead)
		if start < 0 || strings.Contains(html, "{{CSP_NONCE}}") {
			t.Fatal("в странице нет CSP с nonce")
		}
		nonce := html[start+len(lead):]
		nonce = nonce[:strings.IndexByte(nonce, '\'')]
		if len(nonce) != 32 || nonces[nonce] {
			t.Errorf("nonce должен быть 32 hex-символа и новым при каждом запуске: %q", nonce)
		}
		nonces[nonce] = true
		signed := `<script nonce="` + nonce + `">`
		if got, tags := strings.Count(html, signed), strings.Count(html, "<script"); got != 2 || tags != 2 {
			t.Errorf("в странице %d тегов <script>, с nonce — %d, ожидалось 2 и 2", tags, got)
		}
	}
	for _, src := range []string{guiIndexHTML, guiJS} {
		for _, handler := range []string{" onclick=", " onload=", " onerror=", " onmouseover="} {
			if strings.Contains(src, handler) {
				t.Errorf("в разметке есть инлайн-обработчик %q", handler)
			}
		}
	}
}

// TestTrustedPageSource: мост открыт только документу самого zapretctl.
func TestTrustedPageSource(t *testing.T) {
	for uri, want := range map[string]bool{
		"about:blank": true,
		"":            false,
		"data:text/html;charset=utf-8;base64,PCFkb2N0eXBlIGh0bWw+": true, // сам документ окна
		"data:image/svg+xml,<svg onload=alert(1)>":                 false,
		"file:///C:/Users/u/Downloads/a.html":                      false,
		"https://example.com/":                                     false,
		"https://github.com/WildeSR98/zapretctl":                   false,
		"about:srcdoc":                                             false,
	} {
		if got := trustedPageSource(uri); got != want {
			t.Errorf("trustedPageSource(%q) = %v, ожидалось %v", uri, got, want)
		}
	}
}
