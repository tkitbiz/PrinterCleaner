package chart

import (
	"image"
	"math/bits"
	"sync"

	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// 그림(PNG·JPEG)의 글자는 Go의 7×13 비트맵 글꼴로 그린다. 색상표 글자는 영문·숫자뿐이라 충분하고,
// 실행 파일에 들어가므로 따로 설치할 글꼴이 없다. PDF에서는 표준 글꼴 Helvetica를 쓴다.
const (
	glyphAdvance = 7
	glyphHeight  = 13
	glyphAscent  = 11
)

// glyphs는 ' '부터 '~'까지 글자의 줄별 비트(왼쪽 화소가 0번 비트)다.
var glyphs = sync.OnceValue(func() *[95][glyphHeight]uint8 {
	var g [95][glyphHeight]uint8
	f := basicfont.Face7x13
	for r := rune(0x20); r <= 0x7e; r++ {
		_, mask, mp, _, ok := f.Glyph(fixed.Point26_6{}, r)
		if !ok {
			continue
		}
		a := mask.(*image.Alpha)
		for y := 0; y < glyphHeight; y++ {
			for x := 0; x < f.Width; x++ {
				if a.AlphaAt(mp.X+x, mp.Y+y).A >= 0x80 {
					g[r-0x20][y] |= 1 << x
				}
			}
		}
	}
	return &g
})

// glyph는 c의 줄별 비트다. 인쇄할 수 없는 글자는 빈칸이다.
func glyph(c byte) *[glyphHeight]uint8 {
	if c < 0x20 || c > 0x7e {
		c = ' '
	}
	return &glyphs()[c-0x20]
}

func litPixels(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		for _, row := range glyph(s[i]) {
			n += bits.OnesCount8(row)
		}
	}
	return n
}
