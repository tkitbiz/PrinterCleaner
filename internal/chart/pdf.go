package chart

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

const ptPerMM = 72 / 25.4

// WritePDF는 색상표를 PDF 한 쪽으로 쓴다.
// 띠·도형은 벡터로, 글자는 진짜 글자로, 사진은 이미지로 넣어 드라이버가 셋을 구분하게 한다.
// 글꼴은 PDF 표준 글꼴(Helvetica)이라 내장하지 않는다. 만든 시각 같은 바뀌는 값을 넣지 않아
// 같은 색상표면 늘 같은 파일이다.
func (p *Page) WritePDF(w io.Writer) error {
	const firstImage = 6 // 1 카탈로그, 2 쪽 목록, 3 쪽, 4 글꼴, 5 내용, 6~ 사진, 마지막 문서 정보
	var xobj strings.Builder
	for i := range p.Images {
		fmt.Fprintf(&xobj, " /Im%d %d 0 R", i+1, firstImage+i)
	}

	pw := &pdfWriter{w: w}
	pw.raw("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	pw.obj("<< /Type /Catalog /Pages 2 0 R >>")
	pw.obj("<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	pw.obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %s %s]"+
		" /Resources << /Font << /F1 4 0 R >> /XObject <<%s >> >> /Contents 5 0 R >>",
		num(p.Paper.W*ptPerMM), num(p.Paper.H*ptPerMM), xobj.String()))
	pw.obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")

	var d deflater
	data, err := d.deflate(func(z io.Writer) error {
		_, err := z.Write(p.pdfContent())
		return err
	})
	if err != nil {
		return err
	}
	pw.stream("", data)
	for _, im := range p.Images {
		data, err := d.deflate(func(z io.Writer) error { return writeImageRows(z, im) })
		if err != nil {
			return err
		}
		pw.stream(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d"+
			" /ColorSpace /DeviceRGB /BitsPerComponent 8 ", im.Cols, im.Rows), data)
	}
	info := pw.obj("<< /Title (PrinterCleaner nozzle chart) /Producer (PrinterCleaner) >>")

	xref := pw.n
	pw.raw(fmt.Sprintf("xref\n0 %d\n0000000000 65535 f \n", len(pw.offsets)+1))
	for _, off := range pw.offsets {
		pw.raw(fmt.Sprintf("%010d 00000 n \n", off))
	}
	pw.raw(fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R /Info %d 0 R >>\nstartxref\n%d\n%%%%EOF\n",
		len(pw.offsets)+1, info, xref))
	return pw.err
}

// pdfContent는 쪽의 그리기 명령이다. PDF는 왼쪽 아래가 원점이라 y를 뒤집는다.
func (p *Page) pdfContent() []byte {
	var b bytes.Buffer
	var cur RGB
	set := false
	color := func(c RGB) {
		if !set || c != cur {
			fmt.Fprintf(&b, "%s %s %s rg\n", unit(c.R), unit(c.G), unit(c.B))
			cur, set = c, true
		}
	}
	y := func(top, h float64) string { return num((p.Paper.H - top - h) * ptPerMM) }

	for _, r := range p.Rects {
		color(r.Color)
		fmt.Fprintf(&b, "%s %s %s %s re f\n", num(r.X*ptPerMM), y(r.Y, r.H), num(r.W*ptPerMM), num(r.H*ptPerMM))
	}
	for i, im := range p.Images {
		fmt.Fprintf(&b, "q %s 0 0 %s %s %s cm /Im%d Do Q\n",
			num(im.W*ptPerMM), num(im.H*ptPerMM), num(im.X*ptPerMM), y(im.Y, im.H), i+1)
	}
	for _, t := range p.Texts {
		color(t.Color)
		fmt.Fprintf(&b, "BT /F1 %s Tf %s %s Td (%s) Tj ET\n",
			num(t.Size*ptPerMM), num(t.X*ptPerMM), y(t.Y, 0), pdfString(t.S))
	}
	return b.Bytes()
}

func writeImageRows(w io.Writer, im Image) error {
	row := make([]byte, im.Cols*3)
	for j := 0; j < im.Rows; j++ {
		for i := 0; i < im.Cols; i++ {
			c := im.Pixel(i, j)
			row[i*3], row[i*3+1], row[i*3+2] = c.R, c.G, c.B
		}
		if _, err := w.Write(row); err != nil {
			return err
		}
	}
	return nil
}

// deflater는 압축기 하나를 여러 stream에 다시 쓴다(압축기 하나가 1MB 남짓이다).
type deflater struct {
	buf bytes.Buffer
	z   *zlib.Writer
}

// deflate는 fill이 쓴 내용을 압축해 돌려준다. 돌려준 값은 다음 호출 전까지만 유효하다.
func (d *deflater) deflate(fill func(z io.Writer) error) ([]byte, error) {
	d.buf.Reset()
	if d.z == nil {
		d.z = zlib.NewWriter(&d.buf)
	} else {
		d.z.Reset(&d.buf)
	}
	if err := fill(d.z); err != nil {
		return nil, err
	}
	if err := d.z.Close(); err != nil {
		return nil, err
	}
	return d.buf.Bytes(), nil
}

// num은 PDF 숫자다(소수 셋째 자리까지, 끝의 0은 뺀다).
func num(v float64) string {
	return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64)
}

func unit(c uint8) string {
	return strconv.FormatFloat(math.Round(float64(c)/255*10000)/10000, 'f', -1, 64)
}

func pdfString(s string) string {
	return strings.NewReplacer(`\`, `\\`, `(`, `\(`, `)`, `\)`).Replace(s)
}

// pdfWriter는 쓴 바이트 수와 객체 위치를 세며 쓴다. 첫 오류 뒤로는 아무것도 쓰지 않는다.
type pdfWriter struct {
	w       io.Writer
	n       int
	offsets []int
	err     error
}

func (pw *pdfWriter) raw(s string) {
	if pw.err != nil {
		return
	}
	k, err := io.WriteString(pw.w, s)
	pw.n += k
	pw.err = err
}

func (pw *pdfWriter) bytes(b []byte) {
	if pw.err != nil {
		return
	}
	k, err := pw.w.Write(b)
	pw.n += k
	pw.err = err
}

func (pw *pdfWriter) obj(body string) int {
	pw.offsets = append(pw.offsets, pw.n)
	id := len(pw.offsets)
	pw.raw(fmt.Sprintf("%d 0 obj\n%s\nendobj\n", id, body))
	return id
}

func (pw *pdfWriter) stream(dict string, data []byte) int {
	pw.offsets = append(pw.offsets, pw.n)
	id := len(pw.offsets)
	pw.raw(fmt.Sprintf("%d 0 obj\n<< %s/Filter /FlateDecode /Length %d >>\nstream\n", id, dict, len(data)))
	pw.bytes(data)
	pw.raw("\nendstream\nendobj\n")
	return id
}
