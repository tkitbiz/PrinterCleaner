package printer

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// 창을 여는 명령은 시스템 폴더의 rundll32이고, 이름은 셸을 거치지 않는 인자 하나다.
// 시험은 명령을 만들기만 하고 실행하지 않는다(사용자 화면에 창을 띄우지 않는다).
func TestPreferencesCommand(t *testing.T) {
	name := `SABB3C5D (Samsung SL-T1670W Series) "따옴표" & calc`
	cmd, err := preferencesCommand(name)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(filepath.Base(cmd.Path), "rundll32.exe") || !strings.Contains(strings.ToLower(cmd.Path), `\system32\`) {
		t.Errorf("실행 파일: %s", cmd.Path)
	}
	want := []string{"printui.dll,PrintUIEntry", "/e", "/n", name}
	if strings.Join(cmd.Args[1:], "|") != strings.Join(want, "|") {
		t.Errorf("인자: %q", cmd.Args[1:])
	}
}

// 이 PC에 없는 프린터는 창을 열지 않고 ErrNotFound다.
func TestOpenPreferencesUnknown(t *testing.T) {
	if err := OpenPreferences("없는 프린터 PrinterCleaner 시험"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("오류: %v", err)
	}
}
