package main

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"html"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"zapretctl/internal/i18n"
)

// goSources — весь Go-код программы (без тестов): строками из него Go
// отвечает окну.
func goSources(t *testing.T) string {
	t.Helper()
	var parts []string
	for _, dir := range []string{".", filepath.Join("..", "..", "internal")} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			parts = append(parts, string(data))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// В исходнике обратный слэш удвоен, в словаре — как в готовой строке.
	return strings.Join(parts, "\n")
}

var i18nPlaceholder = regexp.MustCompile(`\{\d+\}`)

// TestI18nDictionaryIsCurrent: каждый ключ английского словаря — реальный
// текст интерфейса, иначе перевод отвалился бы молча после правки текста.
// Ключ-шаблон проверяется по частям между {0}, {1}…
func TestI18nDictionaryIsCurrent(t *testing.T) {
	dict := i18n.English()
	sources := strings.ReplaceAll(goSources(t), `\\`, `\`) + "\n" + guiIndexHTML + "\n" + guiJS
	for _, key := range sortedKeys(dict.Text) {
		for _, part := range i18nPlaceholder.Split(key, -1) {
			for _, line := range strings.Split(part, "\n") {
				for _, fragment := range strings.Split(line, ". ") {
					fragment = strings.TrimSpace(strings.Trim(strings.TrimSpace(fragment), ":—"))
					if len([]rune(fragment)) >= 4 && !strings.Contains(sources, fragment) {
						t.Errorf("в исходниках нет текста %q (ключ %q)", fragment, key)
					}
				}
			}
		}
	}
	for key := range dict.HTML {
		if !strings.Contains(guiIndexHTML, `data-i18n="`+key+`"`) {
			t.Errorf("в разметке нет элемента data-i18n=%q", key)
		}
	}
}

// TestGUIPageI18NScript: словарь встроен в страницу как законченный скрипт.
// Битый скрипт браузер отбрасывает целиком, и окно молча остаётся русским.
func TestGUIPageI18NScript(t *testing.T) {
	html := guiPageHTML()
	for _, placeholder := range []string{"/*{{CSS}}*/", "/*{{JS}}*/", "/*{{I18N}}*/"} {
		if strings.Contains(html, placeholder) {
			t.Errorf("в странице остался плейсхолдер %s", placeholder)
		}
	}
	const lead = "var I18N_EN = "
	start := strings.Index(html, lead)
	if start < 0 {
		t.Fatal("в странице нет скрипта со словарём")
	}
	open := strings.LastIndex(html[:start], "<script")
	if open < 0 || strings.Contains(html[open:start], "</script>") {
		t.Fatal("словарь объявлен вне <script>")
	}
	body := html[start+len(lead):]
	end := strings.Index(body, "</script>")
	if end < 0 {
		t.Fatal("скрипт со словарём не закрыт")
	}
	var dict i18n.Dictionary
	if err := json.Unmarshal([]byte(strings.TrimRight(body[:end], " \r\n;")), &dict); err != nil {
		t.Fatalf("словарь в странице не декодируется: %v", err)
	}
	english := i18n.English()
	if len(dict.Text) != len(english.Text) || len(dict.HTML) != len(english.HTML) {
		t.Errorf("в странице %d/%d записей, в словаре %d/%d",
			len(dict.Text), len(dict.HTML), len(english.Text), len(english.HTML))
	}
}

// TestI18nCoversMarkup: каждый статический русский текст разметки есть в
// словаре — скрипт переводит тексты узлов по точному совпадению, без записи
// текст остаётся русским в английском окне.
func TestI18nCoversMarkup(t *testing.T) {
	dict := i18n.English().Text
	for _, text := range htmlTextNodes(guiIndexHTML) {
		if !strings.ContainsFunc(text, func(r rune) bool { return r >= 0x400 && r <= 0x4FF }) {
			continue
		}
		if _, ok := dict[text]; !ok {
			t.Errorf("в словаре нет текста разметки %q", text)
		}
	}
}

var (
	reMarkupSkip        = regexp.MustCompile(`(?s)<!--.*?-->|<(script|style)\b[^>]*>.*?</(script|style)>`)
	reMarkupTag         = regexp.MustCompile(`<[^>]*>`)
	reMarkupPlaceholder = regexp.MustCompile(`\bplaceholder="([^"]*)"`)
	markupVoidElements  = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true,
		"hr": true, "img": true, "input": true, "link": true, "meta": true, "param": true, "source": true,
		"track": true, "wbr": true}
)

// htmlTextNodes — статические тексты разметки, которые скрипт переводит по
// одному: тексты между тегами (по строкам, как в окне) и placeholder.
// Содержимое script/style, элементы с data-i18n (переводятся целиком) и
// data-no-i18n в расчёт не входят.
func htmlTextNodes(doc string) []string {
	var (
		out   []string
		stack []bool // исключён ли элемент и всё вложенное в него
	)
	excluded := func() bool {
		for _, e := range stack {
			if e {
				return true
			}
		}
		return false
	}
	add := func(s string) {
		if excluded() {
			return
		}
		for _, line := range strings.Split(html.UnescapeString(s), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				out = append(out, line)
			}
		}
	}
	body := reMarkupSkip.ReplaceAllString(doc, "")
	for pos := 0; ; {
		loc := reMarkupTag.FindStringIndex(body[pos:])
		if loc == nil {
			add(body[pos:])
			return out
		}
		add(body[pos : pos+loc[0]])
		tag := body[pos+loc[0]+1 : pos+loc[1]-1]
		pos += loc[1]
		if placeholder := reMarkupPlaceholder.FindStringSubmatch(tag); placeholder != nil {
			add(placeholder[1])
		}
		if strings.HasPrefix(tag, "/") {
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		name := strings.ToLower(tag)
		if i := strings.IndexAny(name, " \t\r\n/>"); i >= 0 {
			name = name[:i]
		}
		if markupVoidElements[name] || strings.HasSuffix(tag, "/") {
			continue
		}
		stack = append(stack, strings.Contains(tag, "data-i18n=") || strings.Contains(tag, "data-no-i18n"))
	}
}

// TestI18nTemplates: в переводе используются только те номера, что есть
// в русском шаблоне (скрипт подставляет их по порядку).
func TestI18nTemplates(t *testing.T) {
	for ru, en := range i18n.English().Text {
		count := len(i18nPlaceholder.FindAllStringIndex(ru, -1))
		for _, n := range i18nPlaceholder.FindAllString(en, -1) {
			if num, err := strconv.Atoi(strings.Trim(n, "{}")); err != nil || num >= count {
				t.Errorf("{%s} в переводе %q, а в ключе %q мест %d", strings.Trim(n, "{}"), en, ru, count)
			}
		}
		if count == 0 && strings.ContainsAny(en, "{}") {
			t.Errorf("лишние скобки в переводе %q", en)
		}
	}
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ---------- обратная проверка: исходники → словарь ----------

// i18nNotUI — русские фразы, которых в словаре быть не должно: их окно не
// показывает (вывод CLI) или они предназначены автору проекта, а не
// пользователю (сохранённый отчёт диагностики).
var i18nNotUI = []string{
	"Диагностика zapretctl —",
	"· лог:", // разделитель « · » частей результата, переводить нечего
	"укажите ИМЯ... или -all; список: zapretctl list",
}

// i18nCLIFiles — файлы, целиком относящиеся к CLI: справка и меню команд.
var i18nCLIFiles = map[string]bool{"main.go": true, "menu.go": true}

var (
	reGoVerb     = regexp.MustCompile(`%[0-9.*+\-#]*[a-zA-Z]`)
	reJSKeyword  = regexp.MustCompile(`(return|typeof|case|do|else|in|of|new|delete|void|throw|yield|await)$`)
	reSubstitute = "{x}"
)

func isCyrillic(r rune) bool { return r >= 0x400 && r <= 0x4FF }

// uncoveredRussian — русские фразы текста (между подстановками {0} и
// переводами строк), которых нет ни в одном ключе словаря.
func uncoveredRussian(text, keys string) []string {
	var missing []string
	for _, part := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("{}\n\x00", r) }) {
		part = strings.TrimSpace(strings.Trim(part, ".,:;()"))
		if len([]rune(part)) >= 4 && strings.ContainsFunc(part, isCyrillic) && !strings.Contains(keys, part) {
			missing = append(missing, part)
		}
	}
	return missing
}

func dictionaryKeys() string {
	var sb strings.Builder
	for _, key := range sortedKeys(i18n.English().Text) {
		sb.WriteString(key + "\x00")
	}
	return sb.String()
}

// TestI18nCoversGo: каждая русская фраза строк Go-кода, попадающая в окно,
// есть в словаре — окно получает её от zapretctl (статусы, журналы задач,
// ошибки) и переводит текст целиком. Проверяются команды пакета и все
// внутренние пакеты: их сообщения попадают в журналы задач.
func TestI18nCoversGo(t *testing.T) {
	keys := dictionaryKeys()
	for _, dir := range []string{".", filepath.Join("..", "..", "internal")} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			name := d.Name()
			if err != nil || d.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || i18nCLIFiles[name] {
				return err
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			flagsets := flagSetNames(file)
			var parents []ast.Node
			ast.Inspect(file, func(n ast.Node) bool {
				if n == nil {
					parents = parents[:len(parents)-1]
					return false
				}
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING && !inFlagCall(parents, flagsets) {
					value, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatal(err)
					}
					for _, part := range uncoveredRussian(reGoVerb.ReplaceAllString(value, "\x00"), keys) {
						if !slices.Contains(i18nNotUI, part) {
							t.Errorf("%s:%d: в словаре нет фразы %q", path, fset.Position(lit.Pos()).Line, part)
						}
					}
				}
				parents = append(parents, n)
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// inFlagCall — литерал лежит в вызове, регистрирующем флаг CLI: flag.Bool,
// fs.String и т.п.; это подсказки флагов.
func inFlagCall(parents []ast.Node, flagsets map[string]bool) bool {
	for i := len(parents) - 1; i >= 0; i-- {
		call, ok := parents[i].(*ast.CallExpr)
		if !ok {
			continue
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		pkg, ok := sel.X.(*ast.Ident)
		return ok && (pkg.Name == "flag" || flagsets[pkg.Name])
	}
	return false
}

// flagSetNames — переменные, созданные flag.NewFlagSet.
func flagSetNames(file *ast.File) map[string]bool {
	names := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			return true
		}
		id, ok := assign.Lhs[0].(*ast.Ident)
		if !ok {
			return true
		}
		call, ok := assign.Rhs[0].(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "flag" && sel.Sel.Name == "NewFlagSet" {
				names[id.Name] = true
			}
		}
		return true
	})
	return names
}

// TestI18nCoversScript: каждая русская фраза строкового литерала скрипта
// есть в словаре — скрипт показывает их как есть, через t() или шаблоном.
// Разметка внутри литерала отбрасывается: в окне переводятся тексты узлов.
func TestI18nCoversScript(t *testing.T) {
	keys := dictionaryKeys()
	for _, literal := range jsStringLiterals(guiJS) {
		for _, part := range uncoveredRussian(reMarkupTag.ReplaceAllString(literal, "\x00"), keys) {
			if !slices.Contains(i18nNotUI, part) {
				t.Errorf("в словаре нет фразы %q (app.js)", part)
			}
		}
	}
}

// jsStringLiterals — содержимое строковых и шаблонных литералов JavaScript
// без комментариев; подстановки ${…} в шаблонах заменены на {x}.
func jsStringLiterals(src string) []string {
	var out []string
	i, n := 0, len(src)
	for i < n {
		c := src[i]
		switch {
		case c == '/' && i+1 < n && src[i+1] == '/':
			for i < n && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && src[i+1] == '*':
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return out
			}
			i += end + 4
		case c == '/' && jsRegexStarts(src, i):
			// Регэксп пропускается до непарной «/» вне класса символов.
			class := false
			for i++; i < n; i++ {
				if src[i] == '\\' {
					i++
				} else if src[i] == '[' {
					class = true
				} else if src[i] == ']' {
					class = false
				} else if src[i] == '/' && !class {
					break
				}
			}
			i++
		case c == '\'' || c == '"' || c == '`':
			var b strings.Builder
			for i++; i < n && src[i] != c; i++ {
				switch ch := src[i]; {
				case ch == '\\' && i+1 < n:
					i++
					if src[i] == 'n' {
						b.WriteByte('\n')
					} else {
						b.WriteByte(src[i])
					}
				case ch == '$' && c == '`' && i+1 < n && src[i+1] == '{':
					depth := 1
					for i += 2; i < n && depth > 0; i++ {
						if src[i] == '{' {
							depth++
						} else if src[i] == '}' {
							depth--
						}
					}
					i--
					b.WriteString(reSubstitute)
				default:
					b.WriteByte(ch)
				}
			}
			i++
			out = append(out, b.String())
		default:
			i++
		}
	}
	return out
}

// jsRegexStarts — «/» в позиции i открывает регэксп, а не деление: перед ним
// оператор, открывающая скобка или начало файла.
func jsRegexStarts(src string, i int) bool {
	j := i - 1
	for j >= 0 && strings.ContainsRune(" \t\r\n", rune(src[j])) {
		j--
	}
	if j < 0 {
		return true
	}
	if strings.ContainsRune("(,=:[!&|?{};+-*/%^~<>", rune(src[j])) {
		return true
	}
	return reJSKeyword.MatchString(src[:j+1])
}
