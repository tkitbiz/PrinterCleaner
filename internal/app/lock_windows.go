package app

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// Lock은 이 사용자·이 설정 폴더로 프로그램이 하나만 뜨게 한다. 이미 떠 있으면 already가 true다.
// 이름 있는 뮤텍스는 프로세스가 끝나면(갑자기 끝나도) Windows가 풀어 준다.
func Lock(dir string) (release func(), already bool, err error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, false, err
	}
	sum := sha256.Sum256([]byte(strings.ToLower(abs)))
	name, _ := windows.UTF16PtrFromString(`Local\PrinterCleaner-` + hex.EncodeToString(sum[:8]))
	h, err := windows.CreateMutex(nil, false, name)
	if err == windows.ERROR_ALREADY_EXISTS {
		if h != 0 {
			windows.CloseHandle(h)
		}
		return nil, true, nil
	}
	if h == 0 {
		return nil, false, err
	}
	return func() { windows.CloseHandle(h) }, false, nil
}

// runtimeHasMutex는 이 OS의 Lock이 두 번째 실행을 확실히 막는지다(시험이 본다).
const runtimeHasMutex = true
