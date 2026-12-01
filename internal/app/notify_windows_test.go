package app

import (
	"testing"
	"unsafe"
)

// NOTIFYICONDATAW의 64비트 모양(Microsoft 문서의 C 구조체): 크기 976, szInfoTitle 820, dwInfoFlags 948, hBalloonIcon 968.
// 크기가 다르면 Windows가 알림 칸을 조용히 무시한다(호출은 성공).
func TestNotifyIconDataLayout(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("64비트에서만 잰다")
	}
	var n notifyIconData
	got := []uintptr{unsafe.Sizeof(n), unsafe.Offsetof(n.Info), unsafe.Offsetof(n.InfoTitle), unsafe.Offsetof(n.InfoFlags), unsafe.Offsetof(n.BalloonIcon)}
	want := []uintptr{976, 304, 820, 948, 968}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("크기·위치 %v, 기대 %v", got, want)
		}
	}
}
