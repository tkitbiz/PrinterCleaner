//go:build !windows

package app

// Lock은 떠 있는 프로그램이 통로에 답하면 이미 떠 있는 것으로 본다(리눅스용 잠금은 리눅스 단계에서 단단히 한다).
func Lock(dir string) (release func(), already bool, err error) {
	if info, err := readInstance(dir); err == nil && info.Port > 0 && pingInstance(info) {
		return nil, true, nil
	}
	return func() {}, false, nil
}

// runtimeHasMutex는 이 OS의 Lock이 두 번째 실행을 확실히 막는지다(시험이 본다).
const runtimeHasMutex = false
