package printer

import (
	"testing"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
)

func TestPaperForLocale(t *testing.T) {
	cases := map[string]config.PaperSize{
		"en_US.UTF-8": config.PaperLetter,
		"en-US":       config.PaperLetter,
		"fr_CA":       config.PaperLetter,
		"es_MX@euro":  config.PaperLetter,
		"ko_KR.UTF-8": config.PaperA4,
		"ko-KR":       config.PaperA4,
		"en_GB":       config.PaperA4,
		"de_DE":       config.PaperA4,
		"C":           config.PaperA4,
		"":            config.PaperA4,
	}
	for in, want := range cases {
		if got := paperForLocale(in); got != want {
			t.Errorf("%q: %s, 기대 %s", in, got, want)
		}
	}
}

// 실제 PC의 목록을 읽어 본다(목록이 비어도 오류만 없으면 된다).
func TestListDoesNotFail(t *testing.T) {
	list, err := List()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("설치된 프린터 %d대", len(list))
	if p := DefaultPaper(); p != config.PaperA4 && p != config.PaperLetter {
		t.Errorf("기본 용지 %q", p)
	}
}
