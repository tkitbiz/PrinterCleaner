package chart

import "math"

// 사진 자리에는 프로그램이 계산한 합성 사진을 쓴다. 저작권 문제가 없고 실행 파일이 커지지 않는다.
// 드라이버가 "사진"으로 다루게 하려는 것이라 부드러운 명암이면 된다.

// grayPhoto는 위에서 아래로 어두워지는 배경에 빛을 받은 공과 그림자가 있는 흑백 사진이다.
func grayPhoto(cols, rows int) func(i, j int) RGB {
	aspect := float64(cols) / float64(rows)
	return func(i, j int) RGB {
		x, y := photoXY(i, j, cols, rows)
		v := byte8(sphereScene(x, y, aspect, 0.9, 0.35))
		return RGB{v, v, v}
	}
}

// colorPhoto는 가로로 색상이 한 바퀴 돌고 세로로 옅은 색→짙은 색→어두운 색으로 바뀌는 바탕에,
// 살구색 공 하나를 얹은 컬러 사진이다. 옅은 색·짙은 색·어두운 색을 고루 담는다.
// 공은 원색이 가장 짙은 가운데 줄을 되도록 가리지 않게 오른쪽 아래에 둔다.
func colorPhoto(cols, rows int) func(i, j int) RGB {
	aspect := float64(cols) / float64(rows)
	return func(i, j int) RGB {
		x, y := photoXY(i, j, cols, rows)
		r, g, b := hue(x / aspect)
		if y < 0.5 {
			s := y / 0.5 // 위쪽: 흰색에서 원색으로
			r, g, b = 1-s*(1-r), 1-s*(1-g), 1-s*(1-b)
		} else {
			d := 1 - 0.8*(y-0.5)/0.5 // 아래쪽: 원색에서 어둡게
			r, g, b = r*d, g*d, b*d
		}
		if l, ok := sphere(x, y, 0.82*aspect, 0.68, 0.24); ok {
			r, g, b = 0.98*l, 0.72*l, 0.55*l
		}
		return RGB{byte8(r), byte8(g), byte8(b)}
	}
}

// photoXY는 화소 중심을 높이 1 기준 좌표로 바꾼다(가로는 0..가로세로비).
func photoXY(i, j, cols, rows int) (float64, float64) {
	return (float64(i) + 0.5) / float64(rows), (float64(j) + 0.5) / float64(rows)
}

// sphereScene은 배경(밝기 top→bottom)과 공·그림자를 합친 밝기다.
func sphereScene(x, y, aspect, top, bottom float64) float64 {
	if l, ok := sphere(x, y, 0.45*aspect, 0.45, 0.33); ok {
		return l
	}
	v := top - (top-bottom)*y - 0.12*math.Pow(2*x/aspect-1, 2)
	// 공 아래 오른쪽의 부드러운 그림자
	sx, sy := 0.45*aspect+0.12, 0.45+0.33+0.04
	e := math.Pow((x-sx)/0.36, 2) + math.Pow((y-sy)/0.07, 2)
	if e < 1 {
		v *= 1 - 0.45*(1-e)
	}
	return v
}

// sphere는 (cx,cy)에 있는 반지름 r의 공이 왼쪽 위에서 빛을 받은 밝기다. 공 밖이면 ok가 false다.
func sphere(x, y, cx, cy, r float64) (float64, bool) {
	dx, dy := (x-cx)/r, (y-cy)/r
	d2 := dx*dx + dy*dy
	if d2 >= 1 {
		return 0, false
	}
	nz := math.Sqrt(1 - d2)
	lx, ly, lz := -0.5, -0.6, 0.62
	ln := math.Sqrt(lx*lx + ly*ly + lz*lz)
	diff := math.Max(0, (dx*lx+dy*ly+nz*lz)/ln)
	return clamp01(0.08 + 0.75*diff + 0.3*math.Pow(diff, 24)), true
}

// hue는 h(0..1)의 원색이다.
func hue(h float64) (r, g, b float64) {
	h = math.Mod(h, 1) * 6
	f := h - math.Floor(h)
	switch int(h) {
	case 0:
		return 1, f, 0
	case 1:
		return 1 - f, 1, 0
	case 2:
		return 0, 1, f
	case 3:
		return 0, 1 - f, 1
	case 4:
		return f, 0, 1
	default:
		return 1, 0, 1 - f
	}
}

func clamp01(v float64) float64 { return math.Max(0, math.Min(1, v)) }

func byte8(v float64) uint8 { return uint8(math.Round(255 * clamp01(v))) }
