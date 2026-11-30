package chart

import (
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"math"
)

const (
	MinDPI = 20
	MaxDPI = 1200

	// bandRows는 한 번에 그려 두는 줄 수다. JPEG가 16줄 단위로 읽으므로 16의 배수여야 한다.
	bandRows = 16
)

// WritePNG는 색상표를 dpi 해상도의 PNG로 쓴다(미리보기).
func (p *Page) WritePNG(w io.Writer, dpi int) error {
	r, err := p.raster(dpi)
	if err != nil {
		return err
	}
	return png.Encode(w, r)
}

// WriteJPEG는 색상표를 dpi 해상도의 JPEG로 쓴다(PDF를 받지 않는 프린터용).
func (p *Page) WriteJPEG(w io.Writer, dpi int) error {
	r, err := p.raster(dpi)
	if err != nil {
		return err
	}
	return jpeg.Encode(w, r, &jpeg.Options{Quality: 92})
}

// raster는 Page를 화소로 그린 image.Image다. 전체를 한 번에 그리지 않고 bandRows줄씩만 그려 둔다
// (A4 300dpi 전체면 26MB, 한 띠면 120KB). 위에서 아래로 차례로 읽는 인코더에서 빠르다.
type raster struct {
	page *Page
	s    float64 // mm당 화소
	w, h int
	y0   int    // band에 그려 둔 첫 줄
	band []byte // RGB
}

func (p *Page) raster(dpi int) (*raster, error) {
	if dpi < MinDPI || dpi > MaxDPI {
		return nil, fmt.Errorf("chart: dpi must be %d..%d, got %d", MinDPI, MaxDPI, dpi)
	}
	s := float64(dpi) / 25.4
	r := &raster{
		page: p,
		s:    s,
		w:    int(math.Round(p.Paper.W * s)),
		h:    int(math.Round(p.Paper.H * s)),
		y0:   -2 * bandRows,
	}
	r.band = make([]byte, r.w*bandRows*3)
	return r, nil
}

func (r *raster) ColorModel() color.Model { return color.RGBAModel }
func (r *raster) Bounds() image.Rectangle { return image.Rect(0, 0, r.w, r.h) }

// Opaque를 알려 주면 PNG 인코더가 투명도를 보려고 그림 전체를 한 번 더 읽지 않는다.
func (r *raster) Opaque() bool { return true }

func (r *raster) At(x, y int) color.Color {
	if x < 0 || y < 0 || x >= r.w || y >= r.h {
		return color.White
	}
	if y < r.y0 || y >= r.y0+bandRows {
		r.render(y - y%bandRows)
	}
	i := ((y-r.y0)*r.w + x) * 3
	// band 안을 가리키는 포인터를 돌려줘 화소마다 메모리를 할당하지 않는다.
	// 인코더는 받은 즉시 RGBA()를 부르므로 다음 띠를 그려 값이 바뀌어도 문제없다.
	return (*pixel)(r.band[i : i+3])
}

type pixel [3]byte

func (p *pixel) RGBA() (r, g, b, a uint32) {
	r, g, b = uint32(p[0]), uint32(p[1]), uint32(p[2])
	return r | r<<8, g | g<<8, b | b<<8, 0xffff
}

// render는 y0줄부터 bandRows줄을 그린다.
func (r *raster) render(y0 int) {
	r.y0 = y0
	y1 := min(y0+bandRows, r.h)
	bg := r.band[:(y1-y0)*r.w*3]
	for i := range bg {
		bg[i] = 0xff
	}

	for i := range r.page.Rects {
		rc := &r.page.Rects[i]
		ya, yb := r.spanW(rc.Y, rc.H)
		if yb <= y0 || ya >= y1 {
			continue
		}
		xa, xb := r.spanW(rc.X, rc.W)
		r.fill(xa, xb, max(ya, y0), min(yb, y1), rc.Color)
	}

	for i := range r.page.Images {
		im := &r.page.Images[i]
		ya, yb := r.spanE(im.Y, im.Y+im.H)
		if yb <= y0 || ya >= y1 {
			continue
		}
		xa, xb := r.spanE(im.X, im.X+im.W)
		for y := max(ya, y0); y < min(yb, y1); y++ {
			j := sample(y-ya, yb-ya, im.Rows)
			row := r.band[(y-y0)*r.w*3:]
			for x := max(xa, 0); x < min(xb, r.w); x++ {
				c := im.Pixel(sample(x-xa, xb-xa, im.Cols), j)
				row[x*3], row[x*3+1], row[x*3+2] = c.R, c.G, c.B
			}
		}
	}

	for i := range r.page.Texts {
		t := &r.page.Texts[i]
		u := t.Size / glyphHeight
		top := t.Y - glyphAscent*u
		if ya, yb := r.spanE(top, top+glyphHeight*u); yb <= y0 || ya >= y1 {
			continue
		}
		for k := 0; k < len(t.S); k++ {
			for gy, bits := range glyph(t.S[k]) {
				if bits == 0 {
					continue
				}
				ya, yb := r.spanE(top+float64(gy)*u, top+float64(gy+1)*u)
				ya, yb = max(ya, y0), min(yb, y1)
				if ya >= yb {
					continue
				}
				for gx := 0; gx < 8; gx++ {
					if bits&(1<<gx) != 0 {
						x := t.X + float64(k*glyphAdvance+gx)*u
						xa, xb := r.spanE(x, x+u)
						r.fill(xa, xb, ya, yb, t.Color)
					}
				}
			}
		}
	}
}

// spanW는 a에서 시작해 길이 l(mm)인 구간의 화소 범위다. 길이를 따로 반올림해
// 같은 너비의 띠·선이 어디에 있든 같은 화소 수가 되게 한다. 아무리 가늘어도 1화소는 그린다.
func (r *raster) spanW(a, l float64) (int, int) {
	p := int(math.Round(a * r.s))
	return p, p + max(1, int(math.Round(l*r.s)))
}

// spanE는 a부터 b까지(mm)의 화소 범위다. 양 끝을 반올림해 이웃한 글자 화소가 틈 없이 붙는다.
func (r *raster) spanE(a, b float64) (int, int) {
	pa, pb := int(math.Round(a*r.s)), int(math.Round(b*r.s))
	return pa, max(pb, pa+1)
}

// fill은 band 안의 [xa,xb)×[ya,yb)를 c로 칠한다. ya·yb는 band 안이어야 한다.
func (r *raster) fill(xa, xb, ya, yb int, c RGB) {
	xa, xb = max(xa, 0), min(xb, r.w)
	for y := ya; y < yb; y++ {
		row := r.band[(y-r.y0)*r.w*3:]
		for x := xa; x < xb; x++ {
			row[x*3], row[x*3+1], row[x*3+2] = c.R, c.G, c.B
		}
	}
}

// sample은 n화소로 그린 구간의 k번째 화소가 원본 m화소 중 몇 번째인지다.
func sample(k, n, m int) int {
	return min(m-1, max(0, int((float64(k)+0.5)/float64(n)*float64(m))))
}
