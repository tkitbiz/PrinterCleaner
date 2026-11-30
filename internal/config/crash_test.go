package config

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const crashDirEnv = "PRINTERCLEANER_TEST_CRASH_DIR"

// TestHelperSaveLoop는 TestKilledWhileSaving이 띄우는 자식 프로세스다. 쉬지 않고 저장만 한다.
func TestHelperSaveLoop(t *testing.T) {
	dir := os.Getenv(crashDirEnv)
	if dir == "" {
		t.Skip("TestKilledWhileSaving이 띄울 때만 돈다")
	}
	s := NewStore(dir)
	cfg, _, err := s.Load()
	if err != nil {
		fmt.Println("load error:", err)
		os.Exit(2)
	}
	fmt.Println("ready")
	for i := 0; ; i++ {
		cfg.Schedule.IntervalDays = i%MaxIntervalDays + 1
		if err := s.Save(cfg); err != nil {
			fmt.Println("save error:", err)
			os.Exit(2)
		}
	}
}

// 시나리오 3(실제 프로세스): 저장 도중 강제로 꺼져도 설정과 사본이 온전히 남는다.
func TestKilledWhileSaving(t *testing.T) {
	if testing.Short() {
		t.Skip("-short에서는 건너뜀")
	}
	dir := testDir(t)
	midWrite := 0 // 임시 파일을 남기고 꺼진 회차 — 정말 저장 도중에 껐는지 보여 준다
	defer func() { t.Logf("저장 도중에 꺼진 회차: %d/12", midWrite) }()
	for round := 0; round < 12; round++ {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperSaveLoop$", "-test.count=1")
		cmd.Env = append(os.Environ(), crashDirEnv+"="+dir)
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		line, _ := bufio.NewReader(out).ReadString('\n')
		if !strings.Contains(line, "ready") {
			cmd.Process.Kill()
			cmd.Wait()
			t.Fatalf("자식 프로세스가 준비되지 않음: %q", line)
		}
		time.Sleep(time.Duration(3+round*4) * time.Millisecond) // 끄는 때를 조금씩 바꾼다
		cmd.Process.Kill()
		cmd.Wait()
		for _, name := range listNames(t, dir) {
			if strings.Contains(name, tmpMarker) {
				midWrite++
				break
			}
		}

		cfg, res, err := NewStore(dir).Load()
		if err != nil || res.Status != Loaded {
			t.Fatalf("%d회차: 강제 종료 뒤 상태 %v 문제 %v 오류 %v", round, res.Status, res.Problem, err)
		}
		if d := cfg.Schedule.IntervalDays; d < MinIntervalDays || d > MaxIntervalDays {
			t.Fatalf("%d회차: 주기 값이 이상함 %d", round, d)
		}
		if b, err := os.ReadFile(filepath.Join(dir, backupName)); err == nil {
			if _, _, perr := parse(b); perr != nil {
				t.Fatalf("%d회차: 사본이 깨짐: %v", round, perr)
			}
		}
	}
	for _, name := range listNames(t, dir) {
		if strings.Contains(name, tmpMarker) || strings.Contains(name, brokenMark) {
			t.Errorf("남으면 안 되는 파일: %s", name)
		}
	}
}
