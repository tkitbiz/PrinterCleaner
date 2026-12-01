package app

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// 시나리오 6: 로그인 때 시작은 이 프로그램의 값만 쓰고 지운다. 시험은 시험용 키만 쓰고 끝나면 지운다.
func TestRunKeySync(t *testing.T) {
	b := make([]byte, 6)
	rand.Read(b)
	path := `Software\PrinterCleaner-test-` + hex.EncodeToString(b)
	t.Cleanup(func() { registry.DeleteKey(registry.CURRENT_USER, path) })

	other, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	other.SetStringValue("다른 프로그램", `C:\Other\other.exe`)
	other.Close()

	exe := `C:\Program Files\프린터 클리너\printercleaner.exe`
	k := RunKey{Path: path, Name: "PrinterCleaner", Exe: exe}
	if err := k.Sync(true); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path, "PrinterCleaner"); got != `"`+exe+`" --autostart` {
		t.Errorf("등록 값: %q", got)
	}
	if err := k.Sync(false); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path, "PrinterCleaner"); got != "" {
		t.Errorf("지우지 않음: %q", got)
	}
	if got := read(t, path, "다른 프로그램"); got != `C:\Other\other.exe` {
		t.Errorf("다른 값이 바뀜: %q", got)
	}

	tmp := RunKey{Path: path, Name: "PrinterCleaner", Exe: filepath.Join(os.TempDir(), "go-build123", "exe", "printercleaner.exe")}
	if err := tmp.Sync(true); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path, "PrinterCleaner"); got != "" {
		t.Errorf("임시 실행 파일을 등록함: %q", got)
	}

	// 다른 곳에 설치한 PrinterCleaner를 가리키는 값은, 이 복사본의 "로그인할 때 시작"이 꺼져 있어도 지우지 않는다.
	if err := k.Sync(true); err != nil {
		t.Fatal(err)
	}
	copyOff := RunKey{Path: path, Name: "PrinterCleaner", Exe: `D:\Test\printercleaner.exe`}
	if err := copyOff.Sync(false); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path, "PrinterCleaner"); got != `"`+exe+`" --autostart` {
		t.Errorf("다른 설치의 자동 시작을 지움: %q", got)
	}
}

func read(t *testing.T, path, name string) string {
	t.Helper()
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	v, _, err := k.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return ""
	}
	return v
}
