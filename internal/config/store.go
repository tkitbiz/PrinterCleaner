package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	fileName   = "config.json"
	backupName = "config.json.bak"
	tmpMarker  = ".tmp-"
	brokenMark = ".broken-"
)

var (
	// ErrConflict: 마지막으로 읽은 뒤 다른 프로그램이 파일을 바꿨다. 덮어쓰지 않았다.
	ErrConflict = errors.New("the settings file was changed by another program; reload it before saving")
	// ErrReadOnly: 더 새 버전이 만든 파일이라 읽기만 한다.
	ErrReadOnly = errors.New("the settings file was written by a newer version of PrinterCleaner and is open read-only")

	errNewer = errors.New("written by a newer version")
)

// LoadStatus는 Load가 파일을 어떤 상태로 찾았는지다.
type LoadStatus int

const (
	Loaded         LoadStatus = iota // 정상
	CreatedDefault                   // 파일이 없어 기본값으로 만들었다
	RestoredBackup                   // 파일이 깨져 직전 사본으로 되살렸다
	ResetToDefault                   // 파일과 사본이 모두 깨져(또는 사본이 없어) 기본값으로 시작했다
	ReadOnlyNewer                    // 더 새 버전이 만든 파일 — 읽기만 한다
)

// LoadResult는 Load가 한 일이다. 화면은 이것을 보고 사용자에게 한 번 알린다.
type LoadResult struct {
	Status      LoadStatus
	FileVersion int
	// Problem은 깨진 파일의 문제다(RestoredBackup·ResetToDefault).
	Problem error
	// Preserved는 깨진 파일을 덮어쓰지 않고 다른 이름으로 옮겨 둔 경로다.
	Preserved []string
}

// Store는 설정 파일 하나를 안전하게 읽고 쓴다.
//   - 쓰기는 임시 파일에 다 쓴 뒤 바꿔치기한다. 도중에 꺼져도 이전 것이나 새것 중 하나가 온전히 남는다.
//   - 쓰기 전에 지금 파일을 사본(.bak)으로 남긴다.
//   - 마지막으로 읽은 뒤 파일이 밖에서 바뀌었으면 쓰지 않는다(ErrConflict).
//   - 깨진 파일은 지우거나 덮어쓰지 않고 다른 이름으로 옮겨 둔다.
type Store struct {
	dir string
	now func() time.Time

	mu       sync.Mutex
	known    []byte // 마지막으로 읽거나 쓴 파일 내용. nil이면 파일이 없던 상태
	readOnly bool

	// hook은 시험용이다. 바꿔치기 직전에 오류를 돌려주면 그 자리에서 꺼진 것처럼 멈춘다.
	hook func(point string) error
}

// NewStore는 dir 폴더의 설정 파일을 다루는 Store를 만든다. 폴더는 Load가 만든다.
func NewStore(dir string) *Store {
	return &Store{dir: dir, now: time.Now}
}

// Path는 설정 파일의 경로다.
func (s *Store) Path() string { return filepath.Join(s.dir, fileName) }

// ReadOnly는 마지막 Load가 더 새 버전의 파일을 찾아 읽기 전용이 됐는지다.
func (s *Store) ReadOnly() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readOnly
}

// Load는 설정을 읽는다. 다시 부르면 밖에서 바뀐 내용을 받아들인다.
// 오류는 폴더를 만들거나 파일을 읽고 쓸 수 없을 때만 돌려준다 — 파일이 깨진 것은 오류가 아니라 LoadResult로 알린다.
func (s *Store) Load() (Config, LoadResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return Config{}, LoadResult{}, err
	}
	s.removeTemps()
	s.readOnly = false
	s.known = nil

	main := s.Path()
	data, err := os.ReadFile(main)
	if errors.Is(err, os.ErrNotExist) {
		cfg := Default()
		if err := s.writeConfig(cfg); err != nil {
			return Config{}, LoadResult{}, err
		}
		return cfg, LoadResult{Status: CreatedDefault, FileVersion: CurrentVersion}, nil
	}
	if err != nil {
		return Config{}, LoadResult{}, err // 권한 문제 등 — 깨진 것이 아니므로 건드리지 않는다
	}

	cfg, ver, perr := parse(data)
	switch {
	case perr == nil:
		s.known = data
		return cfg, LoadResult{Status: Loaded, FileVersion: ver}, nil
	case errors.Is(perr, errNewer):
		s.readOnly = true
		s.known = data
		return cfg, LoadResult{Status: ReadOnlyNewer, FileVersion: ver}, nil
	}

	res := LoadResult{FileVersion: ver, Problem: perr}
	moved, err := s.preserve(main)
	if err != nil {
		return Config{}, res, err
	}
	res.Preserved = append(res.Preserved, moved)

	bak := filepath.Join(s.dir, backupName)
	if bdata, err := os.ReadFile(bak); err == nil {
		if bcfg, _, berr := parse(bdata); berr == nil {
			if err := s.writeFile(main, bdata, "main"); err != nil {
				return Config{}, res, err
			}
			s.known = bdata
			res.Status = RestoredBackup
			return bcfg, res, nil
		}
		moved, err := s.preserve(bak)
		if err != nil {
			return Config{}, res, err
		}
		res.Preserved = append(res.Preserved, moved)
	}

	cfg = Default()
	if err := s.writeConfig(cfg); err != nil {
		return Config{}, res, err
	}
	res.Status = ResetToDefault
	return cfg, res, nil
}

// Save는 설정을 검증한 뒤 저장한다. 내용이 그대로면 아무것도 쓰지 않는다
// (자동 저장이 같은 내용을 거듭 써서 직전 사본을 잃지 않게).
// 오류: *ValidationError(저장하지 않음), ErrReadOnly, ErrConflict, 파일 오류.
func (s *Store) Save(cfg Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readOnly {
		return ErrReadOnly
	}

	main := s.Path()
	cur, err := os.ReadFile(main)
	exists := err == nil
	switch {
	case exists:
		if s.known == nil || !bytes.Equal(cur, s.known) {
			return ErrConflict
		}
	case errors.Is(err, os.ErrNotExist):
		// 밖에서 지워졌다. 잃을 내용이 없으므로 그대로 쓴다.
	default:
		return err
	}

	data := encode(cfg)
	if exists && bytes.Equal(cur, data) {
		return nil
	}
	if exists {
		if err := s.writeFile(filepath.Join(s.dir, backupName), cur, "backup"); err != nil {
			return err
		}
	}
	if err := s.writeFile(main, data, "main"); err != nil {
		return err
	}
	s.known = data
	return nil
}

// Changed는 마지막으로 읽거나 쓴 뒤 다른 프로그램이 파일을 바꿨는지다.
// 밖에서 지워진 것은 잃을 내용이 없으므로 바뀐 것으로 보지 않는다(Save가 다시 만든다).
func (s *Store) Changed() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := os.ReadFile(s.Path())
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !bytes.Equal(cur, s.known), nil
}

// Overwrite는 다른 프로그램이 바꾼 파일을 사용자가 고른 cfg로 덮어쓴다.
// 덮어쓴 내용은 직전 사본(.bak)으로 남는다.
func (s *Store) Overwrite(cfg Config) error {
	s.mu.Lock()
	if s.readOnly {
		s.mu.Unlock()
		return ErrReadOnly
	}
	cur, err := os.ReadFile(s.Path())
	switch {
	case err == nil:
		s.known = cur
	case !errors.Is(err, os.ErrNotExist):
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()
	return s.Save(cfg)
}

func (s *Store) writeConfig(cfg Config) error {
	data := encode(cfg)
	if err := s.writeFile(s.Path(), data, "main"); err != nil {
		return err
	}
	s.known = data
	return nil
}

func encode(cfg Config) []byte {
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		// Config에는 직렬화할 수 없는 필드가 없다. 생기면 개발 중에 바로 드러나게 한다.
		panic(fmt.Sprintf("config: cannot encode settings: %v", err))
	}
	return append(b, '\n')
}

// parse는 파일 내용을 읽어 검증까지 한다. 더 새 버전이면 errNewer와 함께,
// 이 버전이 아는 만큼 읽은 설정(그마저 안 되면 기본값)을 돌려준다.
func parse(data []byte) (Config, int, error) {
	var probe struct {
		Version *int `json:"version"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return Config{}, 0, fmt.Errorf("not valid JSON: %w", err)
	}
	if probe.Version == nil {
		return Config{}, 0, errors.New("no format version")
	}
	ver := *probe.Version

	cfg := Default()
	derr := json.Unmarshal(data, &cfg)
	if ver > CurrentVersion {
		cfg.Version = CurrentVersion
		if derr != nil || cfg.Validate() != nil {
			cfg = Default()
		}
		return cfg, ver, errNewer
	}
	if ver < 1 {
		return Config{}, ver, fmt.Errorf("unknown format version %d", ver)
	}
	if derr != nil {
		return Config{}, ver, fmt.Errorf("unreadable settings: %w", derr)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, ver, err
	}
	return cfg, ver, nil
}

// writeFile은 임시 파일에 다 쓰고 디스크에 내린 뒤 path로 바꿔치기한다.
func (s *Store) writeFile(path string, data []byte, point string) error {
	f, err := os.CreateTemp(s.dir, filepath.Base(path)+tmpMarker+"*")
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
	if werr != nil {
		os.Remove(tmp)
		return werr
	}
	if s.hook != nil {
		if err := s.hook(point); err != nil {
			return err // 꺼진 것처럼: 임시 파일을 남기고 바꿔치기하지 않는다
		}
	}
	if err := renameReplace(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	syncDir(s.dir)
	return nil
}

// preserve는 깨진 파일을 덮어쓰지 않도록 "이름.broken-YYYYMMDD-HHMMSS"로 옮긴다.
func (s *Store) preserve(path string) (string, error) {
	base := path + brokenMark + s.now().Format("20060102-150405")
	dst := base
	for i := 2; ; i++ {
		if _, err := os.Lstat(dst); errors.Is(err, os.ErrNotExist) {
			break
		}
		dst = fmt.Sprintf("%s-%d", base, i)
	}
	if err := renameReplace(path, dst); err != nil {
		return "", err
	}
	return dst, nil
}

// removeTemps는 저장 도중 꺼져 남은 임시 파일을 지운다.
func (s *Store) removeTemps() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, fileName) && strings.Contains(name, tmpMarker) {
			os.Remove(filepath.Join(s.dir, name))
		}
	}
}

func renameReplace(from, to string) error {
	var err error
	for i := 0; i < 10; i++ {
		if err = os.Rename(from, to); err == nil || runtime.GOOS != "windows" {
			return err
		}
		// Windows에서는 백신·검색 색인이 잠깐 파일을 잡고 있으면 바꿔치기가 실패한다.
		time.Sleep(20 * time.Millisecond)
	}
	return err
}

// syncDir은 바꿔치기한 이름 변경을 디스크에 내린다. Windows는 폴더 동기화를 지원하지 않아 건너뛴다.
func syncDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}
