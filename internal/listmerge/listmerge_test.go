package listmerge

import "testing"

func TestMerge(t *testing.T) {
	const base = "a\nb\nc\n"
	cases := []struct {
		name, local, base, upstream, elsewhere, want string
		added, removed, kept                         int
		changed                                      bool
	}{
		{"без изменений", "a\nb\nc\n", base, "a\nb\nc\n", "", "a\nb\nc\n", 0, 0, 0, false},
		{"новые записи upstream", "a\nb\nc\n", base, "a\nb\nc\nd\n", "", "a\nb\nc\nd\n", 1, 0, 0, true},
		{"удалено upstream", "a\nb\nc\n", base, "a\nc\n", "", "a\nc\n", 0, 1, 0, true},
		{"пользовательское сохранено", "a\nx\nb\nc\n", base, "a\nb\nd\n", "", "a\nx\nb\nd\n", 1, 1, 1, true},
		{"пользовательское не удаляется", "a\nx\ny\n", base, "a\n", "", "a\nx\ny\n", 0, 0, 2, false},
		// Без base не отличить записи upstream от пользовательских: все они считаются пользовательскими.
		{"без base — объединение", "a\nx\n", "", "a\nb\n", "", "a\nx\nb\n", 1, 0, 2, true},
		{"пустой local", "", base, "a\nb\n", "", "a\nb\n", 2, 0, 0, true},
		{"есть вне списка", "a\n", "a\n", "a\nb\n", "b\n", "a\n", 0, 0, 0, false},
		{"CRLF сохраняется", "a\r\nx\r\n", "a\r\n", "a\r\nb\r\n", "", "a\r\nx\r\nb\r\n", 1, 0, 1, true},
		{"пробелы по краям не мешают", "a\n  x \n", "a\n", "a\nb\n", "", "a\n  x \nb\n", 1, 0, 1, true},
		{"комментарии и пустые строки", "# mine\n\na\n", "a\n", "a\nb\n", "", "# mine\n\na\nb\n", 1, 0, 1, true},
	}
	for _, c := range cases {
		got := Merge([]byte(c.local), []byte(c.base), []byte(c.upstream), []byte(c.elsewhere))
		if got.Added != c.added || got.Removed != c.removed || got.Kept != c.kept || got.Changed != c.changed {
			t.Errorf("%s: +%d −%d, сохранено %d, изменён %v; ожидалось +%d −%d, сохранено %d, изменён %v",
				c.name, got.Added, got.Removed, got.Kept, got.Changed, c.added, c.removed, c.kept, c.changed)
		}
		if !c.changed {
			if got.Data != nil {
				t.Errorf("%s: без изменений Data должно быть пусто, получено %q", c.name, got.Data)
			}
			continue
		}
		if string(got.Data) != c.want {
			t.Errorf("%s: получено %q, ожидалось %q", c.name, got.Data, c.want)
		}
	}
}
