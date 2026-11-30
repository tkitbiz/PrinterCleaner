package chart

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
)

const samplesEnv = "PRINTERCLEANER_CHART_SAMPLES"

// TestWriteSamples는 눈으로 확인할 결과 파일을 남긴다. 환경 변수에 폴더를 주면 돈다.
func TestWriteSamples(t *testing.T) {
	dir := os.Getenv(samplesEnv)
	if dir == "" {
		t.Skip(samplesEnv + "에 폴더를 주면 결과 파일을 남긴다")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name string, fn func(f *os.File) error) {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := fn(f); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for _, preset := range []config.Preset{config.PresetColor, config.PresetMono} {
		for _, ink := range []config.InkUsage{config.InkLight, config.InkNormal, config.InkHeavy} {
			o := testOptions(preset, ink, config.PaperA4)
			p := mustBuild(t, o)
			e := p.Estimate()
			t.Logf("%s/%s: 띠 너비 %.2fmm, 잉크 %.2f%% (C %.0f M %.0f Y %.0f K %.0f mm²)",
				preset, ink, p.StripeWidth, e.Percent(), e.Ink.C, e.Ink.M, e.Ink.Y, e.Ink.K)
			write(fmt.Sprintf("%s-%s.png", preset, ink), func(f *os.File) error { return p.WritePNG(f, 100) })
		}
	}
	extra := testOptions(config.PresetColor, config.InkNormal, config.PaperLetter)
	extra.Chart.ExtraColors = []string{"#FF8800", "#00AA55", "#663399"}
	p := mustBuild(t, extra)
	write("color-normal-extra-letter.png", func(f *os.File) error { return p.WritePNG(f, 100) })
	write("color-normal-extra-letter.pdf", func(f *os.File) error { return p.WritePDF(f) })
	p = mustBuild(t, testOptions(config.PresetColor, config.InkNormal, config.PaperA4))
	write("color-normal.pdf", func(f *os.File) error { return p.WritePDF(f) })
	write("color-normal-300.jpg", func(f *os.File) error { return p.WriteJPEG(f, 300) })
}
