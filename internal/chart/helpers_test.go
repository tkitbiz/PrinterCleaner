package chart

import (
	"testing"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
)

func testOptions(preset config.Preset, ink config.InkUsage, paper config.PaperSize) Options {
	ch := config.Default().Chart
	ch.Preset = preset
	ch.InkUsage = ink
	return Options{Chart: ch, Paper: paper, Date: "2026-12-01", Round: 12}
}

func mustBuild(t *testing.T, o Options) *Page {
	t.Helper()
	p, err := Build(o)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
