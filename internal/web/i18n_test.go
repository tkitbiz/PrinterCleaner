package web

import (
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"sort"
	"strconv"
	"testing"
)

// 화면의 영어 문구마다 한국어 번역이 있고, 쓰지 않는 번역이 남아 있지 않다.
// 문구는 index.html의 data-t·data-t-속성, app.js의 t("…"), 설정 검증 문구(validate.go의 c.add 형식)에서 모은다.
func TestEveryTextIsTranslated(t *testing.T) {
	used := map[string]string{}
	html := mustRead(t, "static/index.html")
	for _, m := range regexp.MustCompile(`<[a-z0-9]+[^>]*\sdata-t(?:\s[^>]*)?>([^<]*)<`).FindAllStringSubmatch(html, -1) {
		used[m[1]] = "index.html"
	}
	for _, m := range regexp.MustCompile(`\sdata-t-[a-z-]+="([^"]*)"`).FindAllStringSubmatch(html, -1) {
		used[m[1]] = "index.html"
	}
	js := mustRead(t, "static/app.js")
	for _, m := range regexp.MustCompile(`\bt\("((?:[^"\\]|\\.)*)"`).FindAllStringSubmatch(js, -1) {
		used[unquote(t, m[1])] = "app.js"
	}
	// 알림 문구는 객체의 key로 넘긴다
	for _, m := range regexp.MustCompile(`\bkey: "((?:[^"\\]|\\.)*)"`).FindAllStringSubmatch(js, -1) {
		used[unquote(t, m[1])] = "app.js"
	}
	// setStatus("…") 문구
	for _, m := range regexp.MustCompile(`\bsetStatus\("((?:[^"\\]|\\.)*)"`).FindAllStringSubmatch(js, -1) {
		used[unquote(t, m[1])] = "app.js"
	}
	for _, f := range validationFormats(t) {
		used[f] = "validate.go"
	}
	delete(used, "")

	ko := map[string]bool{}
	src := mustRead(t, "static/i18n.js")
	for _, m := range regexp.MustCompile(`(?m)^\s*"((?:[^"\\]|\\.)*)":\s*"(?:[^"\\]|\\.)*",\s*$`).FindAllStringSubmatch(src, -1) {
		ko[unquote(t, m[1])] = true
	}
	if len(used) < 50 || len(ko) < 50 {
		t.Fatalf("문구를 제대로 모으지 못함: 쓰는 문구 %d, 번역 %d", len(used), len(ko))
	}

	var missing, unused []string
	for k, where := range used {
		if !ko[k] {
			missing = append(missing, where+": "+k)
		}
	}
	for k := range ko {
		if _, ok := used[k]; !ok {
			unused = append(unused, k)
		}
	}
	sort.Strings(missing)
	sort.Strings(unused)
	for _, m := range missing {
		t.Errorf("번역 없음 — %s", m)
	}
	for _, u := range unused {
		t.Errorf("쓰지 않는 번역 — %s", u)
	}
}

// validationFormats는 validate.go에서 c.add(필드, 코드, "형식", …)의 형식 문자열을 모두 모은다.
func validationFormats(t *testing.T) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "../config/validate.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "add" || len(call.Args) < 3 {
			return true
		}
		if lit, ok := call.Args[2].(*ast.BasicLit); ok && lit.Kind == token.STRING {
			s, _ := strconv.Unquote(lit.Value)
			out = append(out, s)
		}
		return true
	})
	if len(out) < 10 {
		t.Fatalf("검증 문구를 %d개만 찾음", len(out))
	}
	return out
}

func mustRead(t *testing.T, name string) string {
	t.Helper()
	b, err := staticFiles.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func unquote(t *testing.T, s string) string {
	t.Helper()
	u, err := strconv.Unquote(`"` + s + `"`)
	if err != nil {
		t.Fatalf("문자열 %q: %v", s, err)
	}
	return u
}
