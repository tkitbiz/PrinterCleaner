package main

import (
	"bytes"
	"strings"
	"testing"
)

// 모르는 명령이나 잘못된 옵션이면 사용법을 보이고 2로 끝난다(상주하지 않는다).
func TestRunRejectsBadArguments(t *testing.T) {
	for _, args := range [][]string{{"print"}, {"-unknown"}, {"settings", "-unknown"}, {"settings", "extra"}, {"uninstall", "extra"}} {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != 2 {
			t.Errorf("%v: 종료 코드 %d", args, code)
		}
		if out.Len() != 0 || !strings.Contains(errOut.String(), "settings") {
			t.Errorf("%v: 출력 %q / %q", args, out.String(), errOut.String())
		}
	}
}

// -version은 버전만 쓰고 끝난다(상주하지 않는다).
func TestRunVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"-version"}, &out, &errOut); code != 0 || !strings.HasPrefix(out.String(), "PrinterCleaner ") {
		t.Errorf("종료 코드 %d, 출력 %q", code, out.String())
	}
}
