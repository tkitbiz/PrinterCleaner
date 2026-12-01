package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strconv"
	"testing"
)

// 트레이에서 tr(lang, "…")로 쓰는 문구마다 한국어가 있고, 쓰지 않는 번역이 남지 않는다.
func TestTrayTextsTranslated(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "tray.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "tr" && len(call.Args) >= 2 {
			if lit, ok := call.Args[1].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				s, _ := strconv.Unquote(lit.Value)
				used[s] = true
			}
		}
		return true
	})
	if len(used) < 10 {
		t.Fatalf("문구를 %d개만 찾음", len(used))
	}
	var missing, unused []string
	for k := range used {
		if _, ok := trayTexts[k]; !ok {
			missing = append(missing, k)
		}
	}
	for k := range trayTexts {
		if !used[k] {
			unused = append(unused, k)
		}
	}
	sort.Strings(missing)
	sort.Strings(unused)
	for _, m := range missing {
		t.Errorf("번역 없음: %q", m)
	}
	for _, u := range unused {
		t.Errorf("쓰지 않는 번역: %q", u)
	}
}

// 아이콘은 Windows가 읽는 ICO(PNG를 담은) 모양이다.
func TestTrayIcon(t *testing.T) {
	ico := trayIcon()
	if len(ico) < 22+8 {
		t.Fatalf("아이콘이 너무 작음: %d", len(ico))
	}
	if runtimeHasMutex { // Windows
		if ico[2] != 1 || ico[4] != 1 || string(ico[22+1:22+4]) != "PNG" {
			t.Errorf("ICO 머리가 틀림: % x", ico[:26])
		}
	}
}
