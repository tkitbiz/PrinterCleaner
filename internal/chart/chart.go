// Package chart는 노즐을 깨우는 색상표 한 장을 만든다.
// 프로그램이 잉크를 직접 고를 수 없으므로 여러 색·농도·그리는 방식(글자·도형·사진)을 고르게 담아
// 드라이버가 그 기기의 잉크를 모두 쓰게 한다. 좌표와 크기는 모두 mm이고 용지 왼쪽 위가 원점이다.
package chart

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
)

// Paper는 용지 크기다(mm).
type Paper struct {
	Name string
	W, H float64
}

var (
	A4     = Paper{"a4", 210, 297}
	Letter = Paper{"letter", 215.9, 279.4}
)

const (
	// SafeMargin은 가정용 잉크젯 대부분이 인쇄할 수 있는 가장자리 여백이다(여백이 가장 넓은 기종의 아래 여백 기준).
	SafeMargin = 12.7
	// StripeHeight는 색 띠의 높이다. 노즐 줄 길이보다 넉넉히 길어 헤드가 여러 번 지나가며 모든 노즐을 쓴다.
	StripeHeight = 150.0

	contentW     = 180.0 // A4·Letter 어느 쪽에서도 SafeMargin 안에 들어가는 내용 영역
	contentH     = 250.0
	minStripeW   = 0.5 // 600dpi에서 12점 남짓
	gapInGroup   = 0.6
	gapGroup     = 2.4
	photoPxPerMM = 10
)

// coverage는 잉크 사용량 단계별 목표 잉크 면적이다(용지 면적 대비). 띠 너비로 맞춘다.
var coverage = map[config.InkUsage]float64{
	config.InkLight:  0.05,
	config.InkNormal: 0.10,
	config.InkHeavy:  0.20,
}

// tints는 띠마다 찍는 농도(%)다. 옅은 농도에서만 쓰는 라이트 잉크까지 깨운다.
var tints = []int{100, 50, 25}

type RGB struct{ R, G, B uint8 }

var (
	white = RGB{255, 255, 255}
	black = RGB{0, 0, 0}
)

type named struct {
	name string
	c    RGB
}

// baseColors의 앞 넷은 기본 잉크(C·M·Y·K)다.
var baseColors = []named{
	{"C", RGB{0, 255, 255}},
	{"M", RGB{255, 0, 255}},
	{"Y", RGB{255, 255, 0}},
	{"K", black},
	{"R", RGB{255, 0, 0}},
	{"G", RGB{0, 255, 0}},
	{"B", RGB{0, 0, 255}},
}

// Kind는 요소가 색상표에서 맡은 일이다.
type Kind string

const (
	KindStripe     Kind = "stripe"      // 세로 색 띠
	KindLabel      Kind = "label"       // 제목·띠 이름
	KindDate       Kind = "date"        // 날짜·회차
	KindGrayStep   Kind = "gray-step"   // 회색 단계
	KindBlackText  Kind = "black-text"  // 글자로 그린 검정
	KindBlackShape Kind = "black-shape" // 도형으로 그린 검정
	KindGrayPhoto  Kind = "gray-photo"  // 흑백 사진으로 그린 검정·회색
	KindColorPhoto Kind = "color-photo" // 컬러 사진
	KindDiagnostic Kind = "diagnostic"  // 막힘을 눈으로 보는 가는 선
)

type Box struct{ X, Y, W, H float64 }

// Rect는 한 색으로 채운 사각형이다.
type Rect struct {
	Box
	Color RGB
	Kind  Kind
	Name  string // 색 이름("C", 추가 색은 "+1")
	Tint  int    // 농도(%)
}

// Text는 한 줄 글자다. X·Y는 기준선의 왼쪽 끝, Size는 글자 크기(em)다.
type Text struct {
	X, Y  float64
	Size  float64
	Color RGB
	Kind  Kind
	S     string // 영문·숫자만
}

// Image는 프로그램이 계산해 만드는 사진이다. Box에 Cols×Rows 화소로 그린다.
type Image struct {
	Box
	Cols, Rows int
	Pixel      func(i, j int) RGB
	Kind       Kind
}

// Page는 색상표 한 장이다. 그리는 순서는 사각형, 사진, 글자다.
type Page struct {
	Paper  Paper
	Rects  []Rect
	Images []Image
	Texts  []Text
	// StripeWidth는 잉크 사용량에 맞춰 정한 띠 하나의 너비다.
	StripeWidth float64
}

// Options는 색상표를 만드는 데 필요한 값이다.
type Options struct {
	Chart config.Chart
	// Paper는 a4 또는 letter다. auto는 인쇄 경로가 프린터·지역을 보고 정해서 넘긴다.
	Paper config.PaperSize
	// Date는 Chart.DateLabel일 때 찍는 날짜(영문·숫자), Round는 몇 번째 인쇄인지다(0이면 찍지 않는다).
	Date  string
	Round int
}

// Build는 색상표를 만든다. 같은 Options면 늘 같은 결과다.
func Build(opt Options) (*Page, error) {
	paper, err := paperOf(opt.Paper)
	if err != nil {
		return nil, err
	}
	target, ok := coverage[opt.Chart.InkUsage]
	if !ok {
		return nil, fmt.Errorf("chart: unknown ink usage %q", opt.Chart.InkUsage)
	}
	var color bool
	switch opt.Chart.Preset {
	case config.PresetColor:
		color = true
	case config.PresetMono:
	default:
		return nil, fmt.Errorf("chart: unknown preset %q", opt.Chart.Preset)
	}
	if !printable(opt.Date) {
		return nil, fmt.Errorf("chart: date label must be printable ASCII: %q", opt.Date)
	}
	if opt.Round < 0 {
		return nil, fmt.Errorf("chart: negative round %d", opt.Round)
	}

	groups := []named{{"K", black}}
	if color {
		groups = append([]named{}, baseColors...)
		// 흑백 구성에는 검정·회색만 넣으므로 추가 색은 컬러 구성에서만 쓴다.
		for i, s := range opt.Chart.ExtraColors {
			c, err := ParseColor(s)
			if err != nil {
				return nil, err
			}
			groups = append(groups, named{"+" + strconv.Itoa(i+1), c})
		}
	}

	ox := (paper.W - contentW) / 2
	oy := (paper.H - contentH) / 2
	p := &Page{Paper: paper}

	p.text(ox, oy+5, 5, KindLabel, "PrinterCleaner")
	if opt.Chart.DateLabel {
		label := opt.Date
		if opt.Round > 0 {
			label = strings.TrimSpace(label + "  #" + strconv.Itoa(opt.Round))
		}
		if label != "" {
			p.text(ox+60, oy+5, 4, KindDate, label)
		}
	}

	// 같은 검정을 글자·도형·사진으로 나란히 — 드라이버가 대상마다 다른 검정 잉크를 쓰는 기종이 있다.
	row1 := oy + 170
	p.text(ox, row1+10, 6, KindBlackText, "Aa 0123456789")
	p.rect(Box{ox + 48, row1 + 2, 10, 10}, black, KindBlackShape, "K", 100)
	p.image(Box{ox + 64, row1, 24, 16}, KindGrayPhoto, grayPhoto)
	if color {
		p.image(Box{ox + 94, row1, 24, 16}, KindColorPhoto, colorPhoto)
	}

	row2 := oy + 192
	for i := 1; i <= 10; i++ {
		v := uint8(math.Round(255 * (1 - float64(i)/10)))
		p.rect(Box{ox + float64(i-1)*5, row2, 5, 10}, RGB{v, v, v}, KindGrayStep, "K", i*10)
	}
	if opt.Chart.DiagnosticLines {
		inks := groups[:1]
		if color {
			inks = baseColors[:4]
		}
		for k, g := range inks {
			p.diagnostic(ox+60+float64(k)*18, row2, g)
		}
	}

	// 띠 너비는 나머지 요소가 쓰는 잉크를 뺀 만큼으로 정한다. 이름표의 X는 너비를 정한 뒤 채운다.
	top := oy + 10
	first := len(p.Texts)
	for _, g := range groups {
		p.text(0, top+StripeHeight+4.5, 3.5, KindLabel, g.name)
	}
	fixed := p.Estimate().Ink.Total()
	var weight float64
	for _, g := range groups {
		for _, t := range tints {
			weight += inkOf(tint(g.c, t)).Total()
		}
	}
	n := float64(len(groups) * len(tints))
	gaps := float64(len(groups)*(len(tints)-1))*gapInGroup + float64(len(groups)-1)*gapGroup
	w := math.Floor((target*paper.W*paper.H-fixed)/(StripeHeight*weight)*100) / 100
	w = math.Max(minStripeW, math.Min(w, (contentW-gaps)/n))

	x := ox
	for gi, g := range groups {
		p.Texts[first+gi].X = x
		for ti, t := range tints {
			p.rect(Box{x, top, w, StripeHeight}, tint(g.c, t), KindStripe, g.name, t)
			x += w
			if ti < len(tints)-1 {
				x += gapInGroup
			}
		}
		x += gapGroup
	}
	p.StripeWidth = w
	return p, nil
}

// diagnostic은 한 잉크의 가는 선 묶음이다. 위는 가로선, 아래는 세로선이며 선이 끊기거나 빠진 자리는 노즐이 막힌 것이다.
func (p *Page) diagnostic(x, y float64, g named) {
	const line, pitch = 0.1, 0.5
	for i := 0; i < 10; i++ {
		p.rect(Box{x, y + float64(i)*pitch, 14, line}, g.c, KindDiagnostic, g.name, 100)
	}
	for i := 0; i < 28; i++ {
		p.rect(Box{x + float64(i)*pitch, y + 5.2, line, 4.8}, g.c, KindDiagnostic, g.name, 100)
	}
	p.text(x, y+14, 3.5, KindLabel, g.name)
}

func (p *Page) rect(b Box, c RGB, k Kind, name string, tint int) {
	p.Rects = append(p.Rects, Rect{Box: b, Color: c, Kind: k, Name: name, Tint: tint})
}

func (p *Page) text(x, y, size float64, k Kind, s string) {
	p.Texts = append(p.Texts, Text{X: x, Y: y, Size: size, Color: black, Kind: k, S: s})
}

func (p *Page) image(b Box, k Kind, gen func(cols, rows int) func(i, j int) RGB) {
	cols, rows := int(b.W*photoPxPerMM), int(b.H*photoPxPerMM)
	p.Images = append(p.Images, Image{Box: b, Cols: cols, Rows: rows, Pixel: gen(cols, rows), Kind: k})
}

func paperOf(s config.PaperSize) (Paper, error) {
	switch s {
	case config.PaperA4:
		return A4, nil
	case config.PaperLetter:
		return Letter, nil
	}
	return Paper{}, fmt.Errorf("chart: paper must be a4 or letter, got %q", s)
}

// ParseColor는 "#RRGGBB"를 읽는다.
func ParseColor(s string) (RGB, error) {
	if len(s) != 7 || s[0] != '#' {
		return RGB{}, fmt.Errorf("chart: color must be #RRGGBB, got %q", s)
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		return RGB{}, fmt.Errorf("chart: color must be #RRGGBB, got %q", s)
	}
	return RGB{uint8(v >> 16), uint8(v >> 8), uint8(v)}, nil
}

// tint는 c를 pct% 농도로 흰색과 섞은 색이다.
func tint(c RGB, pct int) RGB {
	f := func(v uint8) uint8 {
		return uint8(math.Round(255 - float64(pct)/100*(255-float64(v))))
	}
	return RGB{f(c.R), f(c.G), f(c.B)}
}

func printable(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// Ink는 잉크별로 100% 농도로 칠했다고 친 면적(mm²)이다.
type Ink struct{ C, M, Y, K float64 }

func (a Ink) Total() float64 { return a.C + a.M + a.Y + a.K }

func (a Ink) plus(b Ink, area float64) Ink {
	return Ink{a.C + b.C*area, a.M + b.M*area, a.Y + b.Y*area, a.K + b.K*area}
}

// inkOf는 RGB를 단순한 CMYK(공통 성분을 모두 검정으로)로 바꾼 값이다.
// 실제 변환은 드라이버마다 달라서 추정에만 쓴다.
func inkOf(c RGB) Ink {
	cc, mm, yy := 1-float64(c.R)/255, 1-float64(c.G)/255, 1-float64(c.B)/255
	k := math.Min(cc, math.Min(mm, yy))
	return Ink{cc - k, mm - k, yy - k, k}
}

// Estimate는 색상표가 쓸 잉크의 추정치다.
type Estimate struct {
	Ink      Ink
	PageArea float64 // mm²
}

// Percent는 용지 면적 대비 잉크 면적(%)이다.
func (e Estimate) Percent() float64 { return e.Ink.Total() / e.PageArea * 100 }

// Estimate는 요소마다 면적×잉크로 잉크 사용량을 추정한다.
func (p *Page) Estimate() Estimate {
	var ink Ink
	for _, r := range p.Rects {
		ink = ink.plus(inkOf(r.Color), r.W*r.H)
	}
	for _, im := range p.Images {
		var sum Ink
		for j := 0; j < im.Rows; j++ {
			for i := 0; i < im.Cols; i++ {
				sum = sum.plus(inkOf(im.Pixel(i, j)), 1)
			}
		}
		ink = ink.plus(sum, im.W*im.H/float64(im.Cols*im.Rows))
	}
	for _, t := range p.Texts {
		u := t.Size / glyphHeight
		ink = ink.plus(inkOf(t.Color), float64(litPixels(t.S))*u*u)
	}
	return Estimate{Ink: ink, PageArea: p.Paper.W * p.Paper.H}
}
