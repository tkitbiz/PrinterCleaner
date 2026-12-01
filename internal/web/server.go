// Package web은 설정 화면 서버다. 화면 파일(HTML/CSS/JS)은 실행 파일에 들어 있다.
//
// 데스크톱에서는 이 PC 안(127.0.0.1)의 임의 포트에만 연다. 주소에 든 일회용 토큰을 처음 열 때 쿠키로 바꾸고,
// 그 쿠키가 없는 요청은 거부한다. Host·Origin 머리글도 확인해 다른 사이트가 이 서버를 부르지 못하게 한다.
package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
	"github.com/tkitbiz/PrinterCleaner/internal/history"
	"github.com/tkitbiz/PrinterCleaner/internal/printer"
)

//go:embed static
var staticFiles embed.FS

// DefaultIdleTimeout은 화면이 닫힌 뒤(마지막 요청 뒤) 서버를 내리기까지의 시간이다.
// 열려 있는 화면은 30초마다 신호를 보내므로, 백그라운드 탭에서 타이머가 1분 간격으로 늦춰져도 넉넉하다.
const DefaultIdleTimeout = 3 * time.Minute

// 쿠키는 포트를 가리지 않으므로 포트를 이름에 넣는다(설정 화면 서버가 둘 떠도 서로의 쿠키를 덮지 않게).
const cookiePrefix = "pc_session_"

// Options는 서버가 바깥에 기대는 것이다. 비워 두면 실제 PC의 값을 쓴다(시험에서는 바꿔 넣는다).
type Options struct {
	IdleTimeout  time.Duration
	Printers     func() ([]printer.Installed, error)
	DefaultPaper func() config.PaperSize
	Now          func() time.Time
	Platform     string
	// Print는 색상표 한 장을 프린터로 보낸다(시험에서는 가짜를 넣는다).
	Print func(ctx context.Context, req printer.Request) printer.Result
	// OpenPreferences는 프린터 드라이버의 인쇄 기본 설정 창을 연다(시험에서는 창을 띄우지 않는 가짜를 넣는다).
	OpenPreferences func(name string) error
	// NextRound는 그 프린터로 찍을 색상표의 회차(#번호)다. 없으면 회차를 찍지 않는다.
	NextRound func(printerID string) int
	// History는 최근 실행 기록이다(새것부터). 없으면 기록 구역이 비어 보인다.
	History func(limit int) ([]history.Entry, error)
	// LastSent는 프린터 ID별 마지막으로 보낸 때다.
	LastSent func() map[string]time.Time
	// Failing은 연속 실패로 경고 중인 프린터(ID별)다.
	Failing func() map[string]Failing
	// OnSaved는 설정을 저장한 뒤 불린다(상주 프로그램이 바로 다시 읽게).
	OnSaved func()
	// PendingLoad는 서버를 띄우기 전에 다른 쪽(상주 프로그램)이 읽으면서 생긴 일이다.
	// 깨진 파일을 되살린 일 등을 화면이 처음 열릴 때 한 번 알린다.
	PendingLoad *config.LoadResult
}

// Server는 설정 화면 서버 하나다.
type Server struct {
	store   *config.Store
	opt     Options
	ln      net.Listener
	addr    string
	cookie  string
	token   string // URL()이 돌려주는 첫 토큰
	session string

	saveMu sync.Mutex // 저장은 한 번에 하나씩

	// 인쇄는 서버가 내려갈 때 함께 멈춘다(대기열의 작업을 지운다).
	printCtx  context.Context
	stopPrint context.CancelFunc
	printing  sync.WaitGroup

	mu       sync.Mutex
	tokens   map[string]bool // 아직 쓰지 않은 일회용 토큰
	saved    config.Config   // 마지막으로 읽거나 저장한 설정
	notice   *notice         // 아직 화면에 알리지 않은 읽기 결과
	lastSeen time.Time
	prints   map[string]*printState // 프린터 ID별 마지막 인쇄
}

// New는 설정을 읽고 127.0.0.1의 임의 포트를 연다. 요청은 Run이 받는다.
func New(store *config.Store, opt Options) (*Server, error) {
	if opt.IdleTimeout <= 0 {
		opt.IdleTimeout = DefaultIdleTimeout
	}
	if opt.Printers == nil {
		opt.Printers = printer.List
	}
	if opt.DefaultPaper == nil {
		opt.DefaultPaper = printer.DefaultPaper
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Platform == "" {
		opt.Platform = runtime.GOOS
	}
	if opt.Print == nil {
		opt.Print = printer.Print
	}
	if opt.OpenPreferences == nil {
		opt.OpenPreferences = printer.OpenPreferences
	}
	cfg, res, err := store.Load()
	if err != nil {
		return nil, err
	}
	if p := opt.PendingLoad; p != nil && noticeFrom(*p) != nil && noticeFrom(res) == nil {
		res = *p
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &Server{
		store:    store,
		opt:      opt,
		ln:       ln,
		addr:     ln.Addr().String(),
		cookie:   cookiePrefix + strconv.Itoa(ln.Addr().(*net.TCPAddr).Port),
		token:    randomHex(),
		session:  randomHex(),
		saved:    cfg,
		notice:   noticeFrom(res),
		lastSeen: opt.Now(),
		prints:   map[string]*printState{},
	}
	s.tokens = map[string]bool{s.token: true}
	s.printCtx, s.stopPrint = context.WithCancel(context.Background())
	return s, nil
}

// URL은 화면을 여는 주소다. 토큰은 한 번만 쓸 수 있다.
func (s *Server) URL() string { return "http://" + s.addr + "/?token=" + s.token }

// NewURL은 새 일회용 토큰을 붙인 주소다. 떠 있는 서버로 설정 화면을 다시 열 때 쓴다.
func (s *Server) NewURL() string {
	t := randomHex()
	s.mu.Lock()
	s.tokens[t] = true
	s.lastSeen = s.opt.Now() // 브라우저가 열리기 전에 내려가지 않게
	s.mu.Unlock()
	return "http://" + s.addr + "/?token=" + t
}

// Run은 ctx가 끝나거나 화면이 IdleTimeout 동안 아무 요청도 보내지 않으면 서버를 내리고 돌아온다.
// 인쇄 중에는 화면이 닫혀도 내려가지 않는다. 내려갈 때 남은 인쇄는 취소한다.
func (s *Server) Run(ctx context.Context) error {
	defer func() {
		s.stopPrint()
		s.printing.Wait()
	}()
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(s.ln) }()

	tick := time.NewTicker(min(s.opt.IdleTimeout/4, time.Second))
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return shutdown(srv)
		case err := <-errc:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		case <-tick.C:
			if s.idle() {
				return shutdown(srv)
			}
		}
	}
}

// shutdown은 처리 중인 요청을 1초까지 기다린 뒤 서버를 닫는다.
// 브라우저가 미리 열어 둔 빈 연결까지 기다리면 내려가는 데 5초가 걸린다.
func shutdown(srv *http.Server) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); errors.Is(err, context.DeadlineExceeded) {
		return srv.Close()
	} else {
		return err
	}
}

func (s *Server) idle() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.prints {
		if p.State == printing {
			return false
		}
	}
	return s.opt.Now().Sub(s.lastSeen) >= s.opt.IdleTimeout
}

func (s *Server) touch() {
	s.mu.Lock()
	s.lastSeen = s.opt.Now()
	s.mu.Unlock()
}

// Handler는 서버의 요청 처리기다. 모든 요청이 guard를 지난다.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(staticFiles, "static")
	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /api/state", s.handleState)
	mux.HandleFunc("PUT /api/config", s.handleSave)
	mux.HandleFunc("POST /api/reload", s.handleReload)
	mux.HandleFunc("GET /api/ping", s.handlePing)
	mux.HandleFunc("GET /api/printers", s.handlePrinters)
	mux.HandleFunc("GET /api/chart.png", s.handleChartPNG)
	mux.HandleFunc("GET /api/chart.pdf", s.handleChartPDF)
	mux.HandleFunc("GET /api/estimate", s.handleEstimate)
	mux.HandleFunc("POST /api/print", s.handlePrint)
	mux.HandleFunc("GET /api/prints", s.handlePrints)
	mux.HandleFunc("POST /api/printers/{id}/preferences", s.handlePreferences)
	mux.HandleFunc("GET /api/history", s.handleHistory)
	return s.guard(mux)
}

const csp = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' blob:; connect-src 'self'; " +
	"form-action 'none'; frame-ancestors 'none'; base-uri 'none'"

func (s *Server) guard(next http.Handler) http.Handler {
	_, port, _ := net.SplitHostPort(s.addr)
	hosts := map[string]bool{s.addr: true, "localhost:" + port: true}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")

		// 다른 이름으로 이 포트를 부르는 것(DNS 리바인딩)을 막는다.
		if !hosts[r.Host] {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/" && r.URL.Query().Has("token") {
			s.exchangeToken(w, r)
			return
		}
		if !s.authorized(r) {
			deny(w)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if o := r.Header.Get("Origin"); !hosts[trimScheme(o)] {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
		s.touch()
		next.ServeHTTP(w, r)
	})
}

// exchangeToken은 주소의 일회용 토큰을 세션 쿠키로 바꾸고 토큰 없는 주소로 보낸다(주소창·기록에 토큰이 남지 않게).
func (s *Server) exchangeToken(w http.ResponseWriter, r *http.Request) {
	given := r.URL.Query().Get("token")
	s.mu.Lock()
	ok := false
	for t := range s.tokens {
		if subtle.ConstantTimeCompare([]byte(given), []byte(t)) == 1 {
			ok = true
			delete(s.tokens, t)
			break
		}
	}
	s.mu.Unlock()
	if !ok {
		if s.authorized(r) {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		deny(w)
		return
	}
	s.touch()
	http.SetCookie(w, &http.Cookie{
		Name: s.cookie, Value: s.session, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) authorized(r *http.Request) bool {
	c, err := r.Cookie(s.cookie)
	return err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.session)) == 1
}

func deny(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	w.Write([]byte(deniedPage))
}

// deniedPage는 토큰이 없거나 이미 쓴 주소로 열었을 때의 안내다. 화면 문구 파일을 읽기 전이라 두 언어를 함께 쓴다.
const deniedPage = `<!doctype html><html><head><meta charset="utf-8"><title>PrinterCleaner</title></head><body>
<p>This settings link has expired. Open the settings again from PrinterCleaner.</p>
<p lang="ko">이 설정 주소는 만료되었습니다. PrinterCleaner에서 설정을 다시 여세요.</p>
</body></html>`

func trimScheme(origin string) string {
	const p = "http://"
	if len(origin) > len(p) && origin[:len(p)] == p {
		return origin[len(p):]
	}
	return ""
}

func randomHex() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // 운영체제 난수를 못 얻으면 안전하게 열 수 없다
	}
	return hex.EncodeToString(b)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	data, err := staticFiles.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(data)
}
