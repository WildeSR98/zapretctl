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

// TestMergeHostLists: скачанные списки вливаются в локальные файлы. Без
// прежней версии upstream получается объединение; со второй записи
// сохраняется добавленное пользователем и уходят удалённые upstream записи.
func TestMergeHostLists(t *testing.T) {
	layout := zapret.Layout{Lists: t.TempDir(), Utils: t.TempDir()}
	if err := os.WriteFile(filepath.Join(layout.Lists, "list-general.txt"), []byte("mine.example\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var files []FetchedList
	for _, name := range RepoHostLists {
		files = append(files, FetchedList{Name: name, Data: []byte("new " + name + "\n")})
	}
	backup := ListsBackupDir(layout)
	updates, err := MergeHostLists(layout, backup, files)
	if err != nil {
		t.Fatal(err)
	}
	if len(updates) != len(RepoHostLists) {
		t.Fatalf("обновлено файлов: %d", len(updates))
	}
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(layout.Lists, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if got := read("list-general.txt"); got != "mine.example\nnew list-general.txt\n" {
		t.Errorf("без базы ожидалось объединение: %q", got)
	}
	if got := read("list-google.txt"); got != "new list-google.txt\n" {
		t.Errorf("новый файл: %q", got)
	}
	if _, err := os.Stat(filepath.Join(layout.Lists, "list-general-user.txt")); !os.IsNotExist(err) {
		t.Error("пользовательский файл не должен создаваться")
	}

	// Второе обновление: upstream заменил запись и добавил новую.
	for i := range files {
		files[i].Data = []byte("other " + files[i].Name + "\nextra.example\n")
	}
	updates, err = MergeHostLists(layout, backup, files)
	if err != nil {
		t.Fatal(err)
	}
	general := updates[0]
	if general.Name != "list-general.txt" || general.Added != 2 || general.Removed != 1 || general.Kept != 1 {
		t.Errorf("счётчики: %+v", general)
	}
	if got := read("list-general.txt"); got != "mine.example\nother list-general.txt\nextra.example\n" {
		t.Errorf("слияние: %q", got)
	}
	// Прежний файл сохранён в резервной копии, новая версия upstream стала базой.
	old, err := os.ReadFile(filepath.Join(backup, "list-general.txt"))
	if err != nil || string(old) != "mine.example\nnew list-general.txt\n" {
		t.Errorf("резервная копия: %q, %v", old, err)
	}
	if base, _ := os.ReadFile(filepath.Join(BaseDir(layout), "list-google.txt")); string(base) != "other list-google.txt\nextra.example\n" {
		t.Errorf("база: %q", base)
	}

	// Третье обновление тем же содержимым: файлы не переписываются.
	updates, err = MergeHostLists(layout, backup, files)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range updates {
		if u.Changed {
			t.Errorf("%s переписан без изменений: %+v", u.Name, u)
		}
	}
}

// TestUpdateHostListsAllOrNothing: если хотя бы один файл не скачался,
// скачивание целиком завершается ошибкой.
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

	if _, err := fetchHostListsFrom(context.Background(), srv.URL); err == nil {
		t.Fatal("ожидалась ошибка из-за list-google.txt")
	}
}
