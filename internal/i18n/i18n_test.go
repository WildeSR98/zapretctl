package i18n

import "testing"

func TestT(t *testing.T) {
	if got, want := T("ru", "Главная"), "Главная"; got != want {
		t.Errorf("T(ru) = %q, ожидалось %q", got, want)
	}
	if got, want := T("en", "Главная"), "Home"; got != want {
		t.Errorf("T(en) = %q, ожидалось %q", got, want)
	}
	// Без записи в словаре остаётся исходный текст, а не пустая строка.
	if got, want := T("en", "такого текста в словаре нет"), "такого текста в словаре нет"; got != want {
		t.Errorf("T(en, нет в словаре) = %q, ожидалось %q", got, want)
	}
}

func TestTf(t *testing.T) {
	if got, want := Tf("en", "{0} — готово", "Тесты"), "Тесты — done"; got != want {
		t.Errorf("Tf(en) = %q, ожидалось %q", got, want)
	}
	if got, want := Tf("en", "Ошибка: {0}", "сбой"), "Error: сбой"; got != want {
		t.Errorf("Tf(en, ошибка) = %q, ожидалось %q", got, want)
	}
	if got, want := Tf("ru", "Скачано {0} из {1} МБ", 1, 2), "Скачано 1 из 2 МБ"; got != want {
		t.Errorf("Tf(ru) = %q, ожидалось %q", got, want)
	}
	if got, want := Tf("en", "обновлено {0}", "17:00"), "updated 17:00"; got != want {
		t.Errorf("Tf(en, обновлено) = %q, ожидалось %q", got, want)
	}
}

func TestDefaultLang(t *testing.T) {
	if lang := DefaultLang(); lang != "ru" && lang != "en" {
		t.Errorf("DefaultLang() = %q", lang)
	}
}
