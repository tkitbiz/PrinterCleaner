package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// RunKey는 로그인 때 시작할 프로그램을 적는 레지스트리 자리다(현재 사용자 것이라 관리자 권한이 필요 없다).
// 시험은 Path를 시험용 키로 바꿔 실제 시작 프로그램을 건드리지 않는다.
type RunKey struct {
	Path string // HKCU 아래 경로
	Name string // 값 이름
	Exe  string // 등록할 실행 파일
}

// DefaultRunKey는 실제 시작 프로그램 자리와 지금 실행 파일이다.
func DefaultRunKey() RunKey {
	exe, _ := os.Executable()
	return RunKey{Path: `Software\Microsoft\Windows\CurrentVersion\Run`, Name: "PrinterCleaner", Exe: exe}
}

// Sync는 enable이면 이 실행 파일을 등록하고, 아니면 이 실행 파일을 가리키는 값만 지운다. 다른 값은 건드리지 않는다.
// 다른 곳에 설치한 PrinterCleaner를 가리키는 값은 지우지 않는다(시험용으로 따로 띄운 복사본이 진짜 설치의
// 자동 시작을 끄지 않게). 개발 중 `go run`처럼 임시 폴더의 실행 파일은 등록하지 않는다 — 다음 로그인 때는 이미 지워져 있다.
func (k RunKey) Sync(enable bool) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, k.Path, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	if !enable {
		cur, _, err := key.GetStringValue(k.Name)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		if err != nil || k.Exe == "" || !strings.Contains(strings.ToLower(cur), strings.ToLower(`"`+k.Exe+`"`)) {
			return err
		}
		if err := key.DeleteValue(k.Name); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	if k.Exe == "" || isTemporary(k.Exe) {
		return nil
	}
	want := `"` + k.Exe + `" --autostart`
	if cur, _, err := key.GetStringValue(k.Name); err == nil && cur == want {
		return nil
	}
	return key.SetStringValue(k.Name, want)
}

func isTemporary(exe string) bool {
	tmp, err := filepath.Abs(os.TempDir())
	if err != nil {
		return true
	}
	e := strings.ToLower(filepath.Clean(exe))
	return strings.HasPrefix(e, strings.ToLower(tmp)+string(filepath.Separator)) || strings.Contains(e, `\go-build`)
}
