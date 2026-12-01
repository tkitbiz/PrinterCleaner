package schedule

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

const (
	stateName    = "state.json"
	stateVersion = 1
)

// State는 프린터 ID별 인쇄 기록이다. 사용자가 고치는 설정 파일과 따로 둔다 — 상주 프로그램이 설정 파일을 쓰면
// 열려 있는 설정 화면이 "다른 프로그램이 바꿨다"고 보기 때문이다.
type State struct {
	Version  int                     `json:"version"`
	Printers map[string]PrinterState `json:"printers"`
}

// StateStore는 인쇄 기록 파일 하나를 읽고 쓴다. 쓰기는 임시 파일에 다 쓴 뒤 바꿔치기해 도중에 꺼져도 깨지지 않는다.
// 파일이 깨졌으면 다른 이름으로 남기고 빈 기록으로 시작한다(잃는 것은 "언제 마지막으로 찍었나"뿐이라 다음 예정에 한 장 더 찍는다).
type StateStore struct {
	dir string
	mu  sync.Mutex
	now func() time.Time
}

func NewStateStore(dir string) *StateStore { return &StateStore{dir: dir, now: time.Now} }

func (s *StateStore) Path() string { return filepath.Join(s.dir, stateName) }

// Load는 기록을 읽는다. 없거나 깨졌으면 빈 기록이다.
func (s *StateStore) Load() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

func (s *StateStore) load() State {
	st := State{Version: stateVersion, Printers: map[string]PrinterState{}}
	data, err := os.ReadFile(s.Path())
	if err != nil {
		return st
	}
	var got State
	if json.Unmarshal(data, &got) != nil || got.Version > stateVersion || got.Version < 1 {
		os.Rename(s.Path(), s.Path()+".broken-"+s.now().Format("20060102-150405"))
		return st
	}
	if got.Printers != nil {
		st.Printers = got.Printers
	}
	return st
}

// Update는 기록을 읽어 fn으로 고친 뒤 저장한다. 읽고 쓰는 사이에 다른 갱신이 끼지 않는다.
func (s *StateStore) Update(fn func(st *State)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.load()
	fn(&st)
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return s.write(append(data, '\n'))
}

func (s *StateStore) write(data []byte) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.dir, stateName+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = rename(tmp, s.Path())
	}
	if werr != nil {
		os.Remove(tmp)
	}
	return werr
}

// rename은 바꿔치기한다. Windows에서는 백신·검색 색인이 파일을 잠깐 잡고 있으면 실패해 몇 번 다시 한다.
func rename(from, to string) error {
	var err error
	for i := 0; i < 10; i++ {
		if err = os.Rename(from, to); err == nil || runtime.GOOS != "windows" {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
	return err
}
