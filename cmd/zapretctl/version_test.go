package main

import (
	"regexp"
	"testing"
)

// TestAppVersion: релиз сверяет appVersion с тегом, поэтому версия — ровно
// три числа через точку.
func TestAppVersion(t *testing.T) {
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(appVersion) {
		t.Errorf("appVersion = %q, ожидалось X.Y.Z", appVersion)
	}
}
