// Package i18n — английские тексты окна. Исходные тексты интерфейса русские
// (язык по умолчанию для русской Windows); английский вариант подставляется
// в окне по точному совпадению текста узла, а для строк с подстановками — по
// шаблону вида «Скачано {0} из {1} МБ». Собственный словарь вместо сторонней
// библиотеки: зависимостей нет.
package i18n

import (
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
)

// Langs — языки интерфейса окна.
var Langs = []string{"ru", "en"}

// Dictionary — английский словарь: Text — русский текст (или шаблон с {0},
// {1}…) → английский, HTML — то же для элементов с разметкой (data-i18n).
type Dictionary struct {
	Text map[string]string `json:"text"`
	HTML map[string]string `json:"html"`
}

// englishText — объединение словарей по частям интерфейса.
var englishText = merge(textUI, textJobs, textDiag, textErrors)

func merge(parts ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, part := range parts {
		for k, v := range part {
			out[k] = v
		}
	}
	return out
}

// English возвращает английский словарь.
func English() Dictionary {
	return Dictionary{Text: englishText, HTML: englishHTML}
}

// T переводит русский текст на язык lang («ru» — как есть); без точного
// совпадения возвращает исходный текст. Для строк вне страницы: заголовок
// окна, меню трея, системные диалоги.
func T(lang, text string) string {
	if lang != "en" {
		return text
	}
	if english, ok := englishText[text]; ok {
		return english
	}
	return text
}

// Tf переводит текст с подстановками: format — русский шаблон с {0}, {1}…,
// args — значения по номерам. Так собираются строки вне страницы: подсказка
// трея, уведомление.
func Tf(lang, format string, args ...any) string {
	text := T(lang, format)
	for i, arg := range args {
		text = strings.ReplaceAll(text, "{"+strconv.Itoa(i)+"}", fmt.Sprint(arg))
	}
	return text
}

// DefaultLang — язык интерфейса Windows: русский → "ru", иначе "en".
func DefaultLang() string {
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetUserDefaultUILanguage")
	langID, _, _ := proc.Call()
	// Первичный язык — младшие 10 бит LANGID; русский — 0x19.
	if uint16(langID)&0x3ff == 0x19 {
		return "ru"
	}
	return "en"
}
