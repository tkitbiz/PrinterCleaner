package install

import (
	"strings"
	"testing"
)

// 인자 없이 실행했고 설치된 실행 파일 자신이 아닐 때만 설치를 다룬다(시나리오 5).
func TestOffers(t *testing.T) {
	inst := `C:\Users\홍길동\AppData\Local\Programs\PrinterCleaner\printercleaner.exe`
	cases := []struct {
		name string
		args []string
		self string
		want bool
	}{
		{"내려받은 파일", nil, `C:\Users\홍길동\Downloads\PrinterCleaner-0.1.0-windows-amd64.exe`, true},
		{"설치된 파일", nil, inst, false},
		{"설치된 파일(대소문자 다름)", nil, strings.ToUpper(inst), false},
		{"자동 시작", []string{"--autostart"}, `C:\Downloads\p.exe`, false},
		{"설정 화면", []string{"settings"}, `C:\Downloads\p.exe`, false},
		{"시험 설정 폴더", []string{"-config-dir", `C:\tmp`}, `C:\Downloads\p.exe`, false},
		{"go run", nil, `C:\Users\홍길동\AppData\Local\Temp\go-build123\b001\exe\printercleaner.exe`, false},
	}
	for _, c := range cases {
		if got := offers(c.args, c.self, inst); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// 창 문구마다 한국어가 있고, 채워 넣는 자리(%s·%v) 수가 같다.
func TestTextsTranslated(t *testing.T) {
	for _, en := range []string{msgAskInstall, msgInstallFailed, msgStartFailed, msgAskRemove, msgNotClosed, msgRemoved, msgRemovePartly, msgAskUpdate, msgNewerInstalled} {
		ko, ok := texts[en]
		if !ok {
			t.Errorf("번역 없음: %q", en)
			continue
		}
		if strings.Count(ko, "%") != strings.Count(en, "%") {
			t.Errorf("자리 수 다름: %q / %q", en, ko)
		}
	}
	o := Options{Lang: "ko"}
	if got := o.text(msgAskInstall, `C:\설치`); !strings.Contains(got, `설치 폴더: C:\설치`) {
		t.Errorf("한국어: %q", got)
	}
	o.Lang = "en"
	if got := o.text(msgAskInstall, `C:\x`); !strings.HasPrefix(got, "Install PrinterCleaner") {
		t.Errorf("영어: %q", got)
	}
}

// 시나리오 13: 시험판 < 다음 시험판 < 정식판 < 다음 판. 읽을 수 없는 버전은 가장 앞이다.
func TestCompareVersions(t *testing.T) {
	order := []string{"", "0.0.1", "0.1.0-preview.1", "0.1.0-preview.2", "0.1.0-preview.10", "0.1.0", "0.1.1", "0.2.0", "0.10.0", "1.0.0"}
	for i := range order {
		for j := range order {
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := compareVersions(order[i], order[j]); got != want {
				t.Errorf("%q vs %q: %d, 기대 %d", order[i], order[j], got, want)
			}
		}
	}
	if compareVersions("v0.1.0", "0.1.0") != 0 || compareVersions(" 0.1.0 ", "0.1.0") != 0 {
		t.Error("앞의 v·공백")
	}
}
