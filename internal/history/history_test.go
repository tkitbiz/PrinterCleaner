package history

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func dir(t *testing.T) string { return filepath.Join(t.TempDir(), "프린터 설정", "기록 폴더") }

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.FixedZone("KST", 9*3600))

func entry(i int) Entry {
	return Entry{Time: t0.Add(time.Duration(i) * time.Hour), PrinterID: "p1", Printer: "거실 프린터",
		Trigger: TriggerScheduled, Result: "sent", Round: i + 1}
}

// 시나리오 1: 새것부터 읽고, keep개만 남긴다.
func TestAppendKeepsRecent(t *testing.T) {
	l := New(dir(t))
	for i := 0; i < 15; i++ {
		if err := l.Append(entry(i), 10); err != nil {
			t.Fatal(err)
		}
	}
	got, broken, err := l.Read(0)
	if err != nil || broken != 0 {
		t.Fatal(err, broken)
	}
	if len(got) != 10 || got[0].Round != 15 || got[9].Round != 6 {
		t.Fatalf("남은 기록 %d개, 처음 #%d 끝 #%d", len(got), got[0].Round, got[len(got)-1].Round)
	}
	if got[0].Printer != "거실 프린터" || !got[0].Time.Equal(entry(14).Time) {
		t.Errorf("다시 읽은 값: %+v", got[0])
	}
	if few, _, _ := l.Read(3); len(few) != 3 || few[0].Round != 15 {
		t.Errorf("3개만: %+v", few)
	}
	entries, _ := os.ReadDir(l.dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Errorf("임시 파일이 남음: %s", e.Name())
		}
	}
}

// 시나리오 1: 깨진 줄(쓰다 꺼진 반쪽 줄 등)은 건너뛰고 나머지는 살린다.
func TestBrokenLinesSkipped(t *testing.T) {
	l := New(dir(t))
	l.Append(entry(0), 100)
	f, _ := os.OpenFile(l.Path(), os.O_APPEND|os.O_WRONLY, 0o600)
	fmt.Fprint(f, `{"time":"2026-12-01T11:00:00+09:00","printerId":"p1","res`+"\n"+"아무 글자\n")
	f.Close()
	l.Append(entry(2), 100)
	got, broken, err := l.Read(0)
	if err != nil || broken != 2 || len(got) != 2 || got[0].Round != 3 || got[1].Round != 1 {
		t.Fatalf("기록 %d개 깨짐 %d개: %+v %v", len(got), broken, got, err)
	}
}

func TestReadMissingFile(t *testing.T) {
	got, broken, err := New(dir(t)).Read(10)
	if err != nil || broken != 0 || len(got) != 0 {
		t.Fatalf("%v %d %v", got, broken, err)
	}
}
