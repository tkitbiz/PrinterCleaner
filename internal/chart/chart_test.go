package chart

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
)

var (
	allPapers  = []config.PaperSize{config.PaperA4, config.PaperLetter}
	allPresets = []config.Preset{config.PresetColor, config.PresetMono}
	allInks    = []config.InkUsage{config.InkLight, config.InkNormal, config.InkHeavy}
	eightExtra = []string{"#FF8800", "#00AA55", "#663399", "#99CC00", "#CC0066", "#0099CC", "#996633", "#FFCCDD"}
)

// 시나리오 1: A4·Letter 모두 모든 요소가 인쇄 가능 영역(가장자리 여백 안)에 들어간다.
func TestFitsPrintableArea(t *testing.T) {
	for _, paper := range allPapers {
		for _, preset := range allPresets {
			for _, ink := range allInks {
				for _, extra := range [][]string{nil, eightExtra} {
					o := testOptions(preset, ink, paper)
					o.Chart.ExtraColors = extra
					o.Round = 99999
					p := mustBuild(t, o)
					name := fmt.Sprintf("%s/%s/%s/추가색%d", paper, preset, ink, len(extra))
					for _, b := range allBoxes(p) {
						if b.X < SafeMargin || b.Y < SafeMargin ||
							b.X+b.W > p.Paper.W-SafeMargin || b.Y+b.H > p.Paper.H-SafeMargin {
							t.Errorf("%s: 여백을 넘음 %+v (용지 %gx%g)", name, b, p.Paper.W, p.Paper.H)
						}
					}
				}
			}
		}
	}
}

// allBoxes는 요소가 차지하는 영역이다. 글자는 PDF 글꼴이 더 넓을 수 있어 한 글자를 정사각형으로 넉넉히 잡는다.
func allBoxes(p *Page) []Box {
	var bs []Box
	for _, r := range p.Rects {
		bs = append(bs, r.Box)
	}
	for _, im := range p.Images {
		bs = append(bs, im.Box)
	}
	for _, tx := range p.Texts {
		bs = append(bs, Box{tx.X, tx.Y - tx.Size, float64(len(tx.S)) * tx.Size, 1.3 * tx.Size})
	}
	return bs
}

// 시나리오 2: 컬러 구성에는 합의한 요소가 모두 들어간다.
func TestColorChartHasEverything(t *testing.T) {
	p := mustBuild(t, testOptions(config.PresetColor, config.InkNormal, config.PaperA4))

	want := map[string]RGB{
		"C100": {0, 255, 255}, "C50": {128, 255, 255}, "C25": {191, 255, 255},
		"M100": {255, 0, 255}, "M50": {255, 128, 255}, "M25": {255, 191, 255},
		"Y100": {255, 255, 0}, "Y50": {255, 255, 128}, "Y25": {255, 255, 191},
		"K100": {0, 0, 0}, "K50": {128, 128, 128}, "K25": {191, 191, 191},
		"R100": {255, 0, 0}, "R50": {255, 128, 128}, "R25": {255, 191, 191},
		"G100": {0, 255, 0}, "G50": {128, 255, 128}, "G25": {191, 255, 191},
		"B100": {0, 0, 255}, "B50": {128, 128, 255}, "B25": {191, 191, 255},
	}
	got := stripes(p)
	if len(got) != len(want) {
		t.Errorf("띠 %d개, 기대 %d개: %v", len(got), len(want), got)
	}
	for k, c := range want {
		if got[k] != c {
			t.Errorf("띠 %s 색 %v, 기대 %v", k, got[k], c)
		}
	}

	steps := rectsOf(p, KindGrayStep)
	if len(steps) != 10 {
		t.Fatalf("회색 단계 %d개", len(steps))
	}
	for i, s := range steps {
		if !neutral(s.Color) || s.Tint != (i+1)*10 || (i > 0 && s.Color.R >= steps[i-1].Color.R) {
			t.Errorf("회색 단계 %d: %+v", i, s)
		}
	}
	if steps[9].Color != black {
		t.Errorf("회색 100%%가 검정이 아님: %v", steps[9].Color)
	}

	// 같은 검정을 글자·도형·사진으로
	if tx := textsOf(p, KindBlackText); len(tx) != 1 || tx[0].Color != black || strings.TrimSpace(tx[0].S) == "" {
		t.Errorf("검정 글자: %+v", tx)
	}
	if sh := rectsOf(p, KindBlackShape); len(sh) != 1 || sh[0].Color != black {
		t.Errorf("검정 도형: %+v", sh)
	}
	gray := imageOf(t, p, KindGrayPhoto)
	lo, hi, colored := pixelStats(gray)
	if colored || lo > 40 || hi < 215 {
		t.Errorf("흑백 사진: 가장 어두움 %d 가장 밝음 %d 색 있음 %v", lo, hi, colored)
	}

	photo := imageOf(t, p, KindColorPhoto)
	var reds, greens, blues int
	for j := 0; j < photo.Rows; j++ {
		for i := 0; i < photo.Cols; i++ {
			c := photo.Pixel(i, j)
			switch {
			case c.R > 200 && c.G < 60 && c.B < 60:
				reds++
			case c.G > 200 && c.R < 60 && c.B < 60:
				greens++
			case c.B > 200 && c.R < 60 && c.G < 60:
				blues++
			}
		}
	}
	if reds == 0 || greens == 0 || blues == 0 {
		t.Errorf("컬러 사진에 원색이 고루 없음: 빨강 %d 초록 %d 파랑 %d", reds, greens, blues)
	}

	diag := map[string]RGB{}
	for _, r := range rectsOf(p, KindDiagnostic) {
		diag[r.Name] = r.Color
	}
	for _, n := range []string{"C", "M", "Y", "K"} {
		if diag[n] != got[n+"100"] {
			t.Errorf("진단 선 %s: %v", n, diag[n])
		}
	}
	if len(diag) != 4 {
		t.Errorf("진단 선 색: %v", diag)
	}
}

// 시나리오 2: 흑백 구성에는 검정·회색만 들어간다(추가 색을 줘도).
func TestMonoChartIsNeutral(t *testing.T) {
	o := testOptions(config.PresetMono, config.InkNormal, config.PaperA4)
	o.Chart.ExtraColors = []string{"#FF0000"}
	p := mustBuild(t, o)
	for _, r := range p.Rects {
		if !neutral(r.Color) {
			t.Errorf("색이 있는 사각형: %+v", r)
		}
	}
	for _, tx := range p.Texts {
		if !neutral(tx.Color) {
			t.Errorf("색이 있는 글자: %+v", tx)
		}
	}
	if len(p.Images) != 1 || p.Images[0].Kind != KindGrayPhoto {
		t.Fatalf("사진: %d개", len(p.Images))
	}
	if _, _, colored := pixelStats(p.Images[0]); colored {
		t.Error("흑백 사진에 색이 있음")
	}
	if got := stripes(p); len(got) != 3 || got["K100"] != black {
		t.Errorf("흑백 띠: %v", got)
	}
	for _, r := range rectsOf(p, KindDiagnostic) {
		if r.Name != "K" {
			t.Errorf("흑백 진단 선에 %s", r.Name)
		}
	}
	if e := p.Estimate(); e.Ink.C != 0 || e.Ink.M != 0 || e.Ink.Y != 0 {
		t.Errorf("흑백인데 컬러 잉크 추정: %+v", e.Ink)
	}
}

// 시나리오 3: 띠는 세로로 길고 높이는 150mm 이상이다.
func TestStripesAreTallAndVertical(t *testing.T) {
	for _, preset := range allPresets {
		for _, ink := range allInks {
			p := mustBuild(t, testOptions(preset, ink, config.PaperLetter))
			ss := rectsOf(p, KindStripe)
			for _, s := range ss {
				if s.H < 150 || s.H <= s.W || s.Y != ss[0].Y {
					t.Errorf("%s/%s: 띠 %+v", preset, ink, s)
				}
			}
		}
	}
}

// 시나리오 3: 잉크 사용량은 가볍게 5%·보통 10%·많이 20%(용지 면적 대비)이고, 단계가 오를수록 띠가 넓다.
func TestInkCoverageFollowsUsage(t *testing.T) {
	want := map[config.InkUsage]float64{config.InkLight: 5, config.InkNormal: 10, config.InkHeavy: 20}
	for _, paper := range allPapers {
		for _, preset := range allPresets {
			prevW := 0.0
			for _, ink := range allInks {
				for _, diag := range []bool{true, false} {
					o := testOptions(preset, ink, paper)
					o.Chart.DiagnosticLines = diag
					p := mustBuild(t, o)
					if got := p.Estimate().Percent(); math.Abs(got-want[ink]) > 0.25 {
						t.Errorf("%s/%s/%s 진단선 %v: 잉크 %.2f%%, 기대 %.0f%%", paper, preset, ink, diag, got, want[ink])
					}
					if diag {
						if p.StripeWidth <= prevW {
							t.Errorf("%s/%s/%s: 띠 너비 %.2f가 아래 단계(%.2f)보다 넓지 않음", paper, preset, ink, p.StripeWidth, prevW)
						}
						prevW = p.StripeWidth
					}
				}
			}
		}
	}
}

// 시나리오 3: 색별 예상 면적을 계산한다. 컬러 구성은 네 잉크를 모두 쓰고, 합은 전체와 같다.
func TestInkEstimateByColor(t *testing.T) {
	e := mustBuild(t, testOptions(config.PresetColor, config.InkNormal, config.PaperA4)).Estimate()
	total := e.Ink.Total()
	for name, v := range map[string]float64{"C": e.Ink.C, "M": e.Ink.M, "Y": e.Ink.Y, "K": e.Ink.K} {
		if v < total*0.1 {
			t.Errorf("%s 잉크가 너무 적음: %.0f / %.0f mm²", name, v, total)
		}
	}
	if math.Abs(e.Percent()-total/(210*297)*100) > 1e-9 {
		t.Errorf("비율 계산이 어긋남: %v", e.Percent())
	}
}

// 시나리오 3·4: 추가 색이 많아도 띠는 최소 너비를 지키고, 잉크는 목표보다 적어지지 않는다.
func TestManyExtraColors(t *testing.T) {
	want := map[config.InkUsage]float64{config.InkLight: 5, config.InkNormal: 10, config.InkHeavy: 20}
	for _, ink := range allInks {
		o := testOptions(config.PresetColor, ink, config.PaperA4)
		o.Chart.ExtraColors = eightExtra
		p := mustBuild(t, o)
		got := p.Estimate().Percent()
		t.Logf("추가 색 8개 %s: 띠 너비 %.2fmm, 잉크 %.2f%%", ink, p.StripeWidth, got)
		if p.StripeWidth < minStripeW || got < want[ink]-0.25 {
			t.Errorf("%s: 띠 너비 %.2f 잉크 %.2f%%", ink, p.StripeWidth, got)
		}
		if n := len(rectsOf(p, KindStripe)); n != (7+8)*3 {
			t.Errorf("%s: 띠 %d개", ink, n)
		}
	}
}

// 시나리오 4: 날짜·회차 표시는 켜고 끌 수 있다.
func TestDateLabel(t *testing.T) {
	cases := []struct {
		on    bool
		round int
		want  string
	}{
		{true, 12, "2026-12-01  #12"},
		{true, 0, "2026-12-01"},
		{false, 12, ""},
	}
	for _, c := range cases {
		o := testOptions(config.PresetColor, config.InkNormal, config.PaperA4)
		o.Chart.DateLabel, o.Round = c.on, c.round
		got := ""
		for _, tx := range textsOf(mustBuild(t, o), KindDate) {
			got += tx.S
		}
		if got != c.want {
			t.Errorf("표시 %v 회차 %d: %q, 기대 %q", c.on, c.round, got, c.want)
		}
	}
}

// 시나리오 4: 진단 패턴은 켜고 끌 수 있다.
func TestDiagnosticToggle(t *testing.T) {
	for _, on := range []bool{true, false} {
		o := testOptions(config.PresetColor, config.InkNormal, config.PaperA4)
		o.Chart.DiagnosticLines = on
		if n := len(rectsOf(mustBuild(t, o), KindDiagnostic)); (n > 0) != on {
			t.Errorf("진단 패턴 %v인데 선 %d개", on, n)
		}
	}
}

// 시나리오 4: 추가 색은 100·50·25% 띠로 더해지고 이름표가 붙는다.
func TestExtraColorsAddStripes(t *testing.T) {
	o := testOptions(config.PresetColor, config.InkNormal, config.PaperA4)
	o.Chart.ExtraColors = []string{"#FF8800", "#00aa55"}
	p := mustBuild(t, o)
	got := stripes(p)
	want := map[string]RGB{
		"+1100": {255, 136, 0}, "+150": {255, 196, 128}, "+125": {255, 225, 191},
		"+2100": {0, 170, 85}, "+250": {128, 213, 170}, "+225": {191, 234, 213},
	}
	for k, c := range want {
		if got[k] != c {
			t.Errorf("추가 띠 %s: %v, 기대 %v", k, got[k], c)
		}
	}
	labels := map[string]bool{}
	for _, tx := range textsOf(p, KindLabel) {
		labels[tx.S] = true
	}
	if !labels["+1"] || !labels["+2"] {
		t.Errorf("추가 색 이름표가 없음: %v", labels)
	}
}

func TestRejectsBadOptions(t *testing.T) {
	cases := map[string]func(o *Options){
		"용지 auto":  func(o *Options) { o.Paper = config.PaperAuto },
		"용지 없음":    func(o *Options) { o.Paper = "" },
		"모르는 구성":   func(o *Options) { o.Chart.Preset = "rainbow" },
		"모르는 사용량":  func(o *Options) { o.Chart.InkUsage = "max" },
		"색 이름":     func(o *Options) { o.Chart.ExtraColors = []string{"red"} },
		"짧은 색":     func(o *Options) { o.Chart.ExtraColors = []string{"#12345"} },
		"한글 날짜":    func(o *Options) { o.Date = "12월 1일" },
		"음수 회차":    func(o *Options) { o.Round = -1 },
		"줄바꿈 든 날짜": func(o *Options) { o.Date = "2026\n12" },
	}
	for name, mod := range cases {
		o := testOptions(config.PresetColor, config.InkNormal, config.PaperA4)
		mod(&o)
		if _, err := Build(o); err == nil {
			t.Errorf("%s: 오류 없이 만들어짐", name)
		}
	}
}

func stripes(p *Page) map[string]RGB {
	m := map[string]RGB{}
	for _, r := range rectsOf(p, KindStripe) {
		m[fmt.Sprintf("%s%d", r.Name, r.Tint)] = r.Color
	}
	return m
}

func rectsOf(p *Page, k Kind) []Rect {
	var rs []Rect
	for _, r := range p.Rects {
		if r.Kind == k {
			rs = append(rs, r)
		}
	}
	return rs
}

func textsOf(p *Page, k Kind) []Text {
	var ts []Text
	for _, tx := range p.Texts {
		if tx.Kind == k {
			ts = append(ts, tx)
		}
	}
	return ts
}

func imageOf(t *testing.T, p *Page, k Kind) Image {
	t.Helper()
	for _, im := range p.Images {
		if im.Kind == k {
			return im
		}
	}
	t.Fatalf("%s 사진이 없음", k)
	return Image{}
}

func pixelStats(im Image) (lo, hi uint8, colored bool) {
	lo = 255
	for j := 0; j < im.Rows; j++ {
		for i := 0; i < im.Cols; i++ {
			c := im.Pixel(i, j)
			colored = colored || !neutral(c)
			lo, hi = min(lo, c.R), max(hi, c.R)
		}
	}
	return lo, hi, colored
}

func neutral(c RGB) bool { return c.R == c.G && c.G == c.B }
