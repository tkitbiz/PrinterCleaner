package printer

import (
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// OpenPreferences는 프린터 드라이버의 "인쇄 기본 설정" 창을 연다. 캐논·엡손 등은 이 창의 유지 관리 탭에서 헤드를 청소한다.
// 이 PC에 없는 프린터면 창을 열지 않고 ErrNotFound를 돌려준다(printui가 알 수 없는 오류 창을 띄우지 않게).
// 창은 따로 뜬 프로그램(printui)의 것이라, 브라우저 뒤에 열리고 작업 표시줄에서 깜박일 수 있다.
func OpenPreferences(name string) error {
	list, err := List()
	if err != nil {
		return err
	}
	found := false
	for _, p := range list {
		found = found || p.Name == name
	}
	if !found {
		return ErrNotFound
	}
	cmd, err := preferencesCommand(name)
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// preferencesCommand는 창을 여는 명령이다. 이름은 셸을 거치지 않고 인자 하나로 넘기므로
// 따옴표·괄호가 든 이름도 다른 명령이 되지 않는다. rundll32는 시스템 폴더의 것을 쓴다(PATH에 끼어든 것 말고).
func preferencesCommand(name string) (*exec.Cmd, error) {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	return exec.Command(filepath.Join(sys, "rundll32.exe"), "printui.dll,PrintUIEntry", "/e", "/n", name), nil
}
