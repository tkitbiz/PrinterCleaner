package schedule

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func stateDir(t *testing.T) string { return filepath.Join(t.TempDir(), "프린터 설정", "기록") }

func TestStateStoreRoundTrip(t *testing.T) {
	s := NewStateStore(stateDir(t))
	if st := s.Load(); len(st.Printers) != 0 {
		t.Fatalf("없는 파일인데 기록이 있음: %+v", st)
	}
	when := time.Date(2026, 12, 1, 10, 0, 0, 0, kst)
	if err := s.Update(func(st *State) {
		p := st.Printers["p1"]
		p.RecordSuccess(when)
		st.Printers["p1"] = p
	}); err != nil {
		t.Fatal(err)
	}
	got := NewStateStore(s.dir).Load().Printers["p1"]
	if !got.LastSuccess.Equal(when) || got.Rounds != 1 {
		t.Errorf("다시 읽은 기록: %+v", got)
	}
	entries, _ := os.ReadDir(s.dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Errorf("임시 파일이 남음: %s", e.Name())
		}
	}
}

// 깨진 기록은 다른 이름으로 남기고 빈 기록으로 시작한다.
func TestStateStoreBrokenFile(t *testing.T) {
	s := NewStateStore(stateDir(t))
	os.MkdirAll(s.dir, 0o700)
	os.WriteFile(s.Path(), []byte("{broken"), 0o600)
	if st := s.Load(); len(st.Printers) != 0 {
		t.Fatalf("깨진 파일에서 기록을 읽음: %+v", st)
	}
	entries, _ := os.ReadDir(s.dir)
	kept := false
	for _, e := range entries {
		kept = kept || strings.HasPrefix(e.Name(), "state.json.broken-")
	}
	if !kept {
		t.Error("깨진 파일을 남기지 않음")
	}
}
