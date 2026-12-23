package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"zapretctl/internal/zapret"
)

func TestUpdateHostListsFrom(t *testing.T) {
	mux := http.NewServeMux()
	for _, name := range RepoHostLists {
		n := name
		mux.HandleFunc("/"+n, func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte("new " + n + "\n"))
		})
	}
	srv := httptest.NewServer(mux)
	defer srv.Close()

	layout := zapret.Layout{Lists: t.TempDir()}
	if err := os.WriteFile(filepath.Join(layout.Lists, "list-general.txt"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := fetchHostListsFrom(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	updates, err := StoreHostLists(layout, files)
	if err != nil {
		t.Fatal(err)
	}
	if len(updates) != len(RepoHostLists) {
		t.Fatalf("обновлено файлов: %d", len(updates))
	}
	for _, name := range RepoHostLists {
		got, err := os.ReadFile(filepath.Join(layout.Lists, name))
		if err != nil || string(got) != "new "+name+"\n" {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	// Посторонние/пользовательские файлы не тронуты.
	if _, err := os.Stat(filepath.Join(layout.Lists, "list-general-user.txt")); !os.IsNotExist(err) {
		t.Error("пользовательский файл не должен создаваться")
	}
}

func TestUpdateHostListsAllOrNothing(t *testing.T) {
	mux := http.NewServeMux()
	for _, name := range RepoHostLists {
		n := name
		mux.HandleFunc("/"+n, func(w http.ResponseWriter, r *http.Request) {
			if n == "list-google.txt" {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
			w.Write([]byte("new " + n + "\n"))
		})
	}
	srv := httptest.NewServer(mux)
	defer srv.Close()

	layout := zapret.Layout{Lists: t.TempDir()}
	old := []byte("old-general\n")
	if err := os.WriteFile(filepath.Join(layout.Lists, "list-general.txt"), old, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := fetchHostListsFrom(context.Background(), srv.URL); err == nil {
		t.Fatal("ожидалась ошибка из-за list-google.txt")
	}
	got, _ := os.ReadFile(filepath.Join(layout.Lists, "list-general.txt"))
	if string(got) != string(old) {
		t.Errorf("при ошибке загрузки файл не должен меняться: %q", got)
	}
}
