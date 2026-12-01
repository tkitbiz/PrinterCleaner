package app

import "golang.org/x/sys/windows"

var procGetUserDefaultUILanguage = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetUserDefaultUILanguage")

// osLanguage는 Windows 화면 언어다(한국어면 "ko", 아니면 "en").
func osLanguage() string {
	r, _, _ := procGetUserDefaultUILanguage.Call()
	if r&0x3ff == 0x12 { // LANG_KOREAN
		return "ko"
	}
	return "en"
}
