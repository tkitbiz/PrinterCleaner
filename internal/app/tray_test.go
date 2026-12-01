package app

import (
	"bytes"
	"encoding/binary"
	"go/ast"
	"go/parser"
	"go/token"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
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

// 아이콘은 Windows가 읽는 ICO 모양이고(그 밖은 PNG), 만들 때 메모리를 거의 쓰지 않는다.
// T-023: 경고 아이콘은 오른쪽 아래에 빨간 원과 흰 느낌표가 붙고 나머지는 같다.
func TestTrayIcon(t *testing.T) {
	for _, warn := range []bool{false, true} {
		ico := trayIcon(warn)
		got := iconImage(t, ico)
		if want := trayImage(warn); !bytes.Equal(got.Pix, want.Pix) {
			t.Errorf("경고 %v: 아이콘 파일을 다시 읽은 그림이 다름", warn)
		}
	}
	plain, warn := trayImage(false), trayImage(true)
	red, white := color.NRGBA{220, 38, 38, 255}, color.NRGBA{255, 255, 255, 255}
	checks := []struct {
		x, y int
		want color.NRGBA
	}{{20, 24, red}, {23, 21, white}, {24, 26, red}, {23, 27, white}, {24, 16, white}}
	for _, c := range checks {
		if got := warn.NRGBAAt(c.x, c.y); got != c.want {
			t.Errorf("경고 아이콘 (%d,%d) = %v, 기대 %v", c.x, c.y, got, c.want)
		}
	}
	if plain.NRGBAAt(20, 24) == red || warn.NRGBAAt(5, 5) != plain.NRGBAAt(5, 5) || warn.NRGBAAt(0, 0).A != 0 {
		t.Error("경고 표시가 아닌 곳이 달라짐")
	}
	if runtime.GOOS == "windows" {
		r := testing.Benchmark(func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				trayIcon(true)
			}
		})
		if n := r.AllocedBytesPerOp(); n > 64<<10 {
			t.Errorf("아이콘 하나에 %d바이트를 잡음(대기 메모리가 는다)", n)
		}
	}
}

// iconImage는 trayIcon 파일을 그림으로 되읽는다. Windows는 BMP를 담은 ICO, 그 밖은 PNG다.
func iconImage(t *testing.T, b []byte) *image.NRGBA {
	t.Helper()
	if runtime.GOOS != "windows" {
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		return img.(*image.NRGBA)
	}
	const n = trayIconSize
	le := binary.LittleEndian
	if len(b) != 6+16+40+n*n*4+n*4 || le.Uint16(b[2:]) != 1 || le.Uint16(b[4:]) != 1 || b[6] != n || le.Uint16(b[12:]) != 32 ||
		le.Uint32(b[14:]) != uint32(len(b)-22) || le.Uint32(b[18:]) != 22 {
		t.Fatalf("ICO 머리가 틀림: % x", b[:22])
	}
	h := b[22:]
	if le.Uint32(h) != 40 || le.Uint32(h[4:]) != n || le.Uint32(h[8:]) != 2*n || le.Uint16(h[14:]) != 32 {
		t.Fatalf("BMP 머리가 틀림: % x", h[:40])
	}
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	px := h[40:]
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			o := ((n-1-y)*n + x) * 4
			img.SetNRGBA(x, y, color.NRGBA{px[o+2], px[o+1], px[o], px[o+3]})
		}
	}
	return img
}

// T-023 시나리오 1·5: 경고는 말풍선 첫 줄과 메뉴 맨 위에 보인다. 여러 대면 말풍선은 대수, 메뉴는 프린터마다(5줄을 넘으면 "그 밖에").
func TestWarningTexts(t *testing.T) {
	now := at(13, 0)
	st := Status{Printers: 1, AutoPrint: true, Next: time.Date(2026, 12, 2, 10, 0, 0, 0, kst)}
	if got := tooltip("ko", st, now); got != "PrinterCleaner — 다음 인쇄: 내일 10:00" {
		t.Errorf("경고 없을 때: %q", got)
	}
	if m := warningMenu("ko", nil); len(m) != 0 {
		t.Errorf("경고 없는데 메뉴 줄: %q", m)
	}
	st.Failing = []Failing{{ID: "p1", Name: "거실", Streak: 2}}
	if got := tooltip("ko", st, now); got != "PrinterCleaner — 거실: 2번 연속 인쇄하지 못함\n다음 인쇄: 내일 10:00" {
		t.Errorf("한 대: %q", got)
	}
	if got := tooltip("en", st, now); got != "PrinterCleaner — 거실: could not print 2 times in a row\nNext print: tomorrow 10:00" {
		t.Errorf("한 대(영어): %q", got)
	}
	if m := warningMenu("ko", st.Failing); len(m) != 1 || m[0] != "거실: 2번 연속 인쇄하지 못함 — 설정 열기" {
		t.Errorf("한 대 메뉴: %q", m)
	}
	st.Failing = append(st.Failing, Failing{ID: "p2", Name: "서재", Streak: 3})
	if got := tooltip("ko", st, now); !strings.HasPrefix(got, "PrinterCleaner — 프린터 2대가 연속으로 인쇄하지 못함\n") {
		t.Errorf("두 대: %q", got)
	}
	if m := warningMenu("ko", st.Failing); len(m) != 2 || m[1] != "서재: 3번 연속 인쇄하지 못함 — 설정 열기" {
		t.Errorf("두 대 메뉴: %q", m)
	}
	for i := 3; i <= 7; i++ {
		st.Failing = append(st.Failing, Failing{ID: "x", Name: "프린터", Streak: 2})
	}
	if m := warningMenu("ko", st.Failing); len(m) != maxWarnItems || m[maxWarnItems-1] != "그 밖에 3대도 인쇄하지 못함 — 설정 열기" {
		t.Errorf("일곱 대 메뉴: %q", m)
	}
	st.Failing = []Failing{{ID: "p1", Name: strings.Repeat("긴이름", 60), Streak: 2}}
	got := tooltip("ko", st, now)
	if n := len(utf16.Encode([]rune(got))); n > tooltipMax || !strings.HasSuffix(got, "…") {
		t.Errorf("긴 이름: %d칸 %q", n, got)
	}
}
