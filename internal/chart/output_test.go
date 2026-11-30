package chart

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
)

// 시나리오 5: PNG는 용지 크기·해상도대로 나오고, 띠·도형·회색 단계가 정한 자리에 정한 색으로 찍힌다.
func TestPNGMatchesChart(t *testing.T) {
	for _, c := range []struct {
		paper config.PaperSize
		w, h  int
	}{{config.PaperA4, 827, 1169}, {config.PaperLetter, 850, 1100}} {
		p := mustBuild(t, testOptions(config.PresetColor, config.InkHeavy, c.paper))
		var buf bytes.Buffer
		if err := p.WritePNG(&buf, 100); err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(&buf)
		if err != nil {
			t.Fatal(err)
		}
		if b := img.Bounds(); b.Dx() != c.w || b.Dy() != c.h {
			t.Fatalf("%s: 크기 %v, 기대 %dx%d", c.paper, b, c.w, c.h)
		}
		checkRects(t, string(c.paper), img, p, 100, 0)
		if got := rgbAt(img, 3, 3); got != white {
			t.Errorf("%s: 모서리가 흰색이 아님 %v", c.paper, got)
		}
		title := textsOf(p, KindLabel)[0]
		if !hasDark(img, 100, Box{title.X, title.Y - title.Size, 30, title.Size}) {
			t.Errorf("%s: 제목 글자가 찍히지 않음", c.paper)
		}
		for _, im := range p.Images {
			if !hasDark(img, 100, im.Box) {
				t.Errorf("%s: %s 사진이 찍히지 않음", c.paper, im.Kind)
			}
		}
	}
}

// 시나리오 5: JPEG도 같은 자리에 같은 색이 찍힌다(손실 압축이라 조금의 차이는 허용).
func TestJPEGMatchesChart(t *testing.T) {
	p := mustBuild(t, testOptions(config.PresetColor, config.InkHeavy, config.PaperA4))
	var buf bytes.Buffer
	if err := p.WriteJPEG(&buf, 150); err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 1240 || b.Dy() != 1754 {
		t.Fatalf("크기 %v", b)
	}
	checkRects(t, "jpeg", img, p, 150, 12)
}

func TestRejectsBadDPI(t *testing.T) {
	p := mustBuild(t, testOptions(config.PresetColor, config.InkNormal, config.PaperA4))
	for _, dpi := range []int{0, MinDPI - 1, MaxDPI + 1} {
		if p.WritePNG(io.Discard, dpi) == nil || p.WriteJPEG(io.Discard, dpi) == nil {
			t.Errorf("dpi %d를 받아들임", dpi)
		}
	}
}

// checkRects는 띠·검정 도형·회색 단계의 가운데 화소가 그 색인지 본다.
func checkRects(t *testing.T, name string, img image.Image, p *Page, dpi int, tol int) {
	t.Helper()
	for _, r := range p.Rects {
		if r.Kind != KindStripe && r.Kind != KindBlackShape && r.Kind != KindGrayStep {
			continue
		}
		s := float64(dpi) / 25.4
		got := rgbAt(img, int((r.X+r.W/2)*s), int((r.Y+r.H/2)*s))
		if diff(got, r.Color) > tol {
			t.Errorf("%s: %s %s%d 가운데 색 %v, 기대 %v", name, r.Kind, r.Name, r.Tint, got, r.Color)
		}
	}
}

func rgbAt(img image.Image, x, y int) RGB {
	r, g, b, _ := img.At(x, y).RGBA()
	return RGB{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}
}

func hasDark(img image.Image, dpi int, b Box) bool {
	s := float64(dpi) / 25.4
	for y := int(b.Y * s); y < int((b.Y+b.H)*s); y++ {
		for x := int(b.X * s); x < int((b.X+b.W)*s); x++ {
			if c := rgbAt(img, x, y); int(c.R)+int(c.G)+int(c.B) < 3*160 {
				return true
			}
		}
	}
	return false
}

func diff(a, b RGB) int {
	d := 0
	for _, v := range []int{int(a.R) - int(b.R), int(a.G) - int(b.G), int(a.B) - int(b.B)} {
		d = max(d, v, -v)
	}
	return d
}

// 시나리오 5: PDF는 형식이 올바르고(목차가 가리키는 위치에 객체가 있다) 요소가 빠짐없이 들어간다.
func TestPDFIsWellFormed(t *testing.T) {
	for _, c := range []struct {
		paper config.PaperSize
		box   string
	}{{config.PaperA4, "[0 0 595.276 841.89]"}, {config.PaperLetter, "[0 0 612 792]"}} {
		p := mustBuild(t, testOptions(config.PresetColor, config.InkNormal, c.paper))
		var buf bytes.Buffer
		if err := p.WritePDF(&buf); err != nil {
			t.Fatal(err)
		}
		doc := buf.Bytes()
		objs := parsePDF(t, doc)

		if !bytes.Contains(objs[3], []byte("/MediaBox "+c.box)) {
			t.Errorf("%s: 쪽 크기: %s", c.paper, objs[3])
		}
		if !bytes.Contains(objs[4], []byte("/BaseFont /Helvetica")) {
			t.Errorf("글꼴: %s", objs[4])
		}
		content := string(streamOf(t, objs[5]))
		if n := strings.Count(content, " re f\n"); n != len(p.Rects) {
			t.Errorf("%s: 사각형 %d개, 기대 %d개", c.paper, n, len(p.Rects))
		}
		if n := strings.Count(content, ") Tj ET\n"); n != len(p.Texts) {
			t.Errorf("%s: 글자 %d줄, 기대 %d줄", c.paper, n, len(p.Texts))
		}
		if !strings.Contains(content, "(PrinterCleaner) Tj") || !strings.Contains(content, "(2026-12-01  #12) Tj") {
			t.Errorf("%s: 제목·날짜 글자가 없음", c.paper)
		}
		for i, im := range p.Images {
			if !strings.Contains(content, fmt.Sprintf("/Im%d Do", i+1)) {
				t.Errorf("사진 %d를 그리지 않음", i+1)
			}
			if n := len(streamOf(t, objs[6+i])); n != im.Cols*im.Rows*3 {
				t.Errorf("사진 %d 데이터 %d바이트, 기대 %d", i+1, n, im.Cols*im.Rows*3)
			}
		}
	}
}

// parsePDF는 xref 표를 따라 객체를 읽는다. 위치가 하나라도 어긋나면 실패한다.
func parsePDF(t *testing.T, doc []byte) map[int][]byte {
	t.Helper()
	if !bytes.HasPrefix(doc, []byte("%PDF-1.4\n")) || !bytes.HasSuffix(doc, []byte("%%EOF\n")) {
		t.Fatal("PDF 머리나 끝이 틀림")
	}
	m := regexp.MustCompile(`startxref\n(\d+)\n%%EOF\n$`).FindSubmatch(doc)
	if m == nil {
		t.Fatal("startxref가 없음")
	}
	xref, _ := strconv.Atoi(string(m[1]))
	if !bytes.HasPrefix(doc[xref:], []byte("xref\n0 ")) {
		t.Fatalf("startxref %d가 xref를 가리키지 않음", xref)
	}
	lines := strings.Split(string(doc[xref:]), "\n")
	count, _ := strconv.Atoi(strings.Fields(lines[1])[1])
	objs := map[int][]byte{}
	for id := 1; id < count; id++ {
		entry := lines[2+id]
		if len(entry) != 19 || !strings.HasSuffix(entry, " 00000 n ") {
			t.Fatalf("xref 항목 %d 형식: %q", id, entry)
		}
		off, _ := strconv.Atoi(entry[:10])
		head := fmt.Sprintf("%d 0 obj\n", id)
		if !bytes.HasPrefix(doc[off:], []byte(head)) {
			t.Fatalf("객체 %d의 위치 %d가 틀림", id, off)
		}
		end := bytes.Index(doc[off:], []byte("\nendobj\n"))
		objs[id] = doc[off+len(head) : off+end]
	}
	if !bytes.Contains(doc[xref:], []byte(fmt.Sprintf("/Size %d /Root 1 0 R", count))) {
		t.Error("trailer가 틀림")
	}
	return objs
}

// streamOf는 객체의 stream을 /Length만큼 읽어 푼다.
func streamOf(t *testing.T, obj []byte) []byte {
	t.Helper()
	m := regexp.MustCompile(`/Length (\d+) >>\nstream\n`).FindSubmatchIndex(obj)
	if m == nil {
		t.Fatalf("stream이 아님: %.80s", obj)
	}
	n, _ := strconv.Atoi(string(obj[m[2]:m[3]]))
	data := obj[m[1] : m[1]+n]
	if !bytes.HasPrefix(obj[m[1]+n:], []byte("\nendstream")) {
		t.Fatal("/Length가 stream 길이와 다름")
	}
	z, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// 시나리오 6: 같은 설정·같은 날짜면 결과가 바이트까지 같고, 날짜가 다르면 달라진다.
func TestSameInputSameOutput(t *testing.T) {
	render := func(o Options) [3][]byte {
		var out [3][]byte
		for i, fn := range []func(p *Page, w io.Writer) error{
			func(p *Page, w io.Writer) error { return p.WritePDF(w) },
			func(p *Page, w io.Writer) error { return p.WritePNG(w, 72) },
			func(p *Page, w io.Writer) error { return p.WriteJPEG(w, 72) },
		} {
			var buf bytes.Buffer
			if err := fn(mustBuild(t, o), &buf); err != nil {
				t.Fatal(err)
			}
			out[i] = buf.Bytes()
		}
		return out
	}
	o := testOptions(config.PresetColor, config.InkNormal, config.PaperA4)
	o.Chart.ExtraColors = []string{"#FF8800"}
	a, b := render(o), render(o)
	o.Date = "2026-12-08"
	c := render(o)
	for i, name := range []string{"PDF", "PNG", "JPEG"} {
		if !bytes.Equal(a[i], b[i]) {
			t.Errorf("%s: 같은 입력인데 결과가 다름", name)
		}
		if bytes.Equal(a[i], c[i]) {
			t.Errorf("%s: 날짜가 달라도 결과가 같음", name)
		}
	}
}

// 시나리오 7: 300dpi 그림을 만들 때 그림 전체 크기의 버퍼를 잡지 않는다.
// A4 300dpi 전체를 한 번에 그리면 26MB다. 할당 총량(누적)이 4MB를 넘으면 실패한다.
func TestRasterMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("-short에서는 건너뜀")
	}
	p := mustBuild(t, testOptions(config.PresetColor, config.InkNormal, config.PaperA4))
	const limit = 4 << 20
	for _, c := range []struct {
		name  string
		write func(w io.Writer) error
	}{
		{"PNG 300dpi", func(w io.Writer) error { return p.WritePNG(w, 300) }},
		{"JPEG 300dpi", func(w io.Writer) error { return p.WriteJPEG(w, 300) }},
		{"JPEG 600dpi", func(w io.Writer) error { return p.WriteJPEG(w, 600) }},
		{"PDF", func(w io.Writer) error { return p.WritePDF(w) }},
	} {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		start := time.Now()
		cw := &countWriter{}
		if err := c.write(cw); err != nil {
			t.Fatal(err)
		}
		took := time.Since(start)
		runtime.ReadMemStats(&after)
		alloc := after.TotalAlloc - before.TotalAlloc
		t.Logf("%s: 할당 총 %.2fMB, 결과 %.2fMB, %v", c.name, float64(alloc)/(1<<20), float64(cw.n)/(1<<20), took.Round(time.Millisecond))
		if alloc > limit {
			t.Errorf("%s: 할당 총 %.1fMB가 한도 %dMB를 넘음", c.name, float64(alloc)/(1<<20), limit>>20)
		}
	}
}

// 화소를 읽을 때 메모리를 할당하지 않는다(A4 300dpi는 870만 화소).
func TestRasterAtDoesNotAllocate(t *testing.T) {
	p := mustBuild(t, testOptions(config.PresetColor, config.InkNormal, config.PaperA4))
	r, err := p.raster(300)
	if err != nil {
		t.Fatal(err)
	}
	x, y := 0, 0
	allocs := testing.AllocsPerRun(10000, func() {
		r.At(x, y).RGBA()
		x = (x + 7) % r.w
		y = (y + 1) % 64
	})
	if allocs != 0 {
		t.Errorf("화소마다 할당 %.1f번", allocs)
	}
}

type countWriter struct{ n int }

func (w *countWriter) Write(b []byte) (int, error) { w.n += len(b); return len(b), nil }
