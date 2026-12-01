//go:build browser

// 브라우저 시험: 설치된 Chrome(없으면 Edge)을 화면 없이 띄워 개발자 도구 연결로 조작한다.
// 진짜 마우스·키보드를 쓰지 않으므로 같은 PC에서 일하는 사용자의 입력과 섞이지 않는다.
// 느려서 커밋 훅이 아니라 푸시 훅에서 돈다: go test -tags browser ./internal/web
package web

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
	"github.com/tkitbiz/PrinterCleaner/internal/history"
	"github.com/tkitbiz/PrinterCleaner/internal/printer"
)

const shotsEnv = "PRINTERCLEANER_UI_SHOTS"

var (
	browserOnce sync.Once
	browserCtx  context.Context
	browserErr  error
	userAgent   string
	stopBrowser = func() {}
)

func TestMain(m *testing.M) {
	code := m.Run()
	stopBrowser()
	os.Exit(code)
}

func browserPath() string {
	if p := os.Getenv("PRINTERCLEANER_BROWSER"); p != "" {
		return p
	}
	for _, p := range []string{
		`C:\Program Files\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
		`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
	} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	for _, name := range []string{"google-chrome", "chromium", "chromium-browser", "microsoft-edge"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

// sharedBrowser는 시험 전체가 함께 쓰는 브라우저 하나를 띄운다. 시험마다 새 탭을 연다.
func sharedBrowser(t *testing.T) context.Context {
	t.Helper()
	browserOnce.Do(func() {
		path := browserPath()
		if path == "" {
			browserErr = fmt.Errorf("no browser")
			return
		}
		profile, err := os.MkdirTemp("", "printercleaner-browser-")
		if err != nil {
			browserErr = err
			return
		}
		opts := append(chromedp.DefaultExecAllocatorOptions[:],
			chromedp.ExecPath(path),
			chromedp.UserDataDir(profile),
			chromedp.WindowSize(1000, 1000),
		)
		actx, cancelA := chromedp.NewExecAllocator(context.Background(), opts...)
		bctx, cancelB := chromedp.NewContext(actx)
		stopBrowser = func() {
			cancelB()
			cancelA()
			os.RemoveAll(profile)
		}
		v, err := chromedp.CallBrowser(bctx, browser.GetVersion, cdp.Empty{})
		userAgent, browserErr, browserCtx = v.UserAgent, err, bctx
	})
	if browserErr != nil {
		if browserErr.Error() == "no browser" {
			t.Skip("Chrome·Edge가 없어 건너뜀")
		}
		t.Fatal(browserErr)
	}
	return browserCtx
}

type uiPage struct {
	t   *testing.T
	ctx context.Context
	srv *Server
	dir string
}

// openPage는 dir의 설정으로 서버를 띄우고 새 탭에서 일회용 주소로 연다. lang은 브라우저 언어다.
func openPage(t *testing.T, dir, lang string) *uiPage {
	t.Helper()
	return openPageWith(t, dir, lang, Options{})
}

func openPageWith(t *testing.T, dir, lang string, opt Options) *uiPage {
	t.Helper()
	bctx := sharedBrowser(t)
	srv := newTestServer(t, dir, opt)
	rctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { srv.Run(rctx); close(done) }()
	t.Cleanup(func() { stop(); <-done })

	tctx, cancelTab := chromedp.NewContext(bctx)
	t.Cleanup(cancelTab)
	tctx, cancelTime := context.WithTimeout(tctx, 90*time.Second)
	t.Cleanup(cancelTime)
	p := &uiPage{t: t, ctx: tctx, srv: srv, dir: dir}
	call(p, emulation.SetUserAgentOverride, emulation.SetUserAgentOverrideParams{UserAgent: userAgent, AcceptLanguage: lang})
	p.run(chromedp.Navigate(srv.URL()))
	p.waitReady()
	return p
}

func (p *uiPage) waitReady() {
	p.t.Helper()
	p.waitJS(`!document.querySelector("#main").hidden && document.querySelector("#status").textContent !== ""`)
}

func (p *uiPage) run(actions ...chromedp.Action[chromedp.Void]) {
	p.t.Helper()
	if err := chromedp.Do(p.ctx, actions...); err != nil {
		p.t.Fatal(err)
	}
}

// call은 개발자 도구 명령 하나를 보낸다.
func call[P, R any](p *uiPage, cmd cdp.Command[P, R], params P) R {
	p.t.Helper()
	r, err := chromedp.Call(p.ctx, cmd, params)
	if err != nil {
		p.t.Fatal(err)
	}
	return r
}

func evalJS[T any](p *uiPage, js string) T {
	p.t.Helper()
	v, err := chromedp.Run(p.ctx, chromedp.Evaluate[T](js, chromedp.EvalAwaitPromise))
	if err != nil {
		p.t.Fatalf("%v: %s", err, js)
	}
	return v
}

// exec는 값을 돌려주지 않는 문장을 실행한다(프로미스면 끝날 때까지 기다린다).
func (p *uiPage) exec(js string) {
	p.t.Helper()
	evalJS[bool](p, "(async () => { "+js+"; return true; })()")
}

func (p *uiPage) str(js string) string {
	p.t.Helper()
	return evalJS[string](p, js)
}

func (p *uiPage) truth(js string) bool {
	p.t.Helper()
	return evalJS[bool](p, "!!("+js+")")
}

func (p *uiPage) waitJS(cond string) {
	p.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		if p.truth(cond) {
			return
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("기다린 조건이 되지 않음: %s\n상태 줄: %q", cond, p.str(`document.querySelector("#status").textContent`))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// typeInto는 칸을 비우고 진짜 키 입력(개발자 도구의 입력 신호)으로 글자를 넣는다.
func (p *uiPage) typeInto(sel, text string) {
	p.t.Helper()
	p.run(chromedp.Focus(chromedp.CSS(sel)))
	p.exec(fmt.Sprintf(`document.querySelector(%q).select()`, sel))
	p.run(chromedp.KeyEvent(kb.Delete), chromedp.SendKeys(chromedp.CSS(sel), text))
}

func (p *uiPage) click(sel string) {
	p.t.Helper()
	p.run(chromedp.Click(chromedp.CSS(sel)))
}

// choose는 고르기 칸의 값을 바꾸고 change를 알린다.
func (p *uiPage) choose(sel, value string) {
	p.t.Helper()
	p.exec(fmt.Sprintf(`const e = document.querySelector(%q); e.value = %q; e.dispatchEvent(new Event("change", {bubbles: true}))`, sel, value))
}

func (p *uiPage) waitSaved() {
	p.t.Helper()
	p.waitJS(`lastStatus && lastStatus.key === "Saved" && !saving && timer === null`)
}

func (p *uiPage) file() config.Config {
	p.t.Helper()
	return mustReadConfig(p.t, p.dir)
}

func (p *uiPage) waitFile(desc string, ok func(config.Config) bool) config.Config {
	p.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		data, err := os.ReadFile(filepath.Join(p.dir, "config.json"))
		var cfg config.Config
		if err == nil && json.Unmarshal(data, &cfg) == nil && ok(cfg) {
			return cfg
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("파일이 %s 상태가 되지 않음: %s", desc, data)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (p *uiPage) shot(name string) {
	p.t.Helper()
	dir := os.Getenv(shotsEnv)
	if dir == "" {
		return
	}
	buf, err := chromedp.Run(p.ctx, chromedp.FullScreenshot(100))
	if err != nil {
		p.t.Fatal(err)
	}
	os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, name+".png"), buf, 0o644); err != nil {
		p.t.Fatal(err)
	}
}

// 시나리오 2: 바꾸면 바로 저장되고 새로고침해도 남는다. 틀린 값은 칸 옆에 모두 알리고, 나머지 변경은 저장한다.
func TestBrowserAutoSave(t *testing.T) {
	p := openPage(t, testDir(t), "en-US")
	p.typeInto("#intervalDays", "14")
	p.waitSaved()
	if got := p.file().Schedule.IntervalDays; got != 14 {
		t.Fatalf("파일의 주기 %d", got)
	}
	p.run(chromedp.Reload())
	p.waitReady()
	if v := p.str(`document.querySelector("#intervalDays").value`); v != "14" {
		t.Fatalf("새로고침 뒤 %q", v)
	}

	p.typeInto("#intervalDays", "0")
	p.typeInto("#failureThreshold", "0")
	p.click(`input[name="inkUsage"][value="heavy"]`)
	p.waitJS(`lastStatus && lastStatus.key.startsWith("Fix the marked items. Your other") && !saving && timer === null`)
	for _, id := range []string{"intervalDays", "failureThreshold"} {
		msg := p.str(fmt.Sprintf(`document.querySelector("#err-%s").textContent`, id))
		if !strings.Contains(msg, "between") || !p.truth(fmt.Sprintf(`document.querySelector("#%s").getAttribute("aria-invalid") === "true"`, id)) {
			t.Errorf("%s 오류 표시: %q", id, msg)
		}
	}
	cfg := p.file()
	if cfg.Schedule.IntervalDays != 14 || cfg.Notify.FailureThreshold != 2 || cfg.Chart.InkUsage != config.InkHeavy {
		t.Errorf("파일: 주기 %d 알림 %d 잉크 %s", cfg.Schedule.IntervalDays, cfg.Notify.FailureThreshold, cfg.Chart.InkUsage)
	}
	p.shot("errors")

	p.typeInto("#intervalDays", "5")
	p.typeInto("#failureThreshold", "3")
	p.waitSaved()
	if p.str(`document.querySelector("#err-intervalDays").textContent`) != "" || p.truth(`document.querySelector("[aria-invalid]")`) {
		t.Error("고친 뒤에도 오류 표시가 남음")
	}
	if cfg := p.file(); cfg.Schedule.IntervalDays != 5 || cfg.Notify.FailureThreshold != 3 {
		t.Errorf("고친 값: %d %d", cfg.Schedule.IntervalDays, cfg.Notify.FailureThreshold)
	}
}

// 잃지 않기: 입력하자마자(자동 저장 대기 중에) 탭을 닫아도 저장된다.
func TestBrowserSavesOnClose(t *testing.T) {
	p := openPage(t, testDir(t), "en-US")
	p.typeInto("#intervalDays", "21")
	call(p, page.Close, cdp.Empty{})
	p.waitFile("주기 21", func(c config.Config) bool { return c.Schedule.IntervalDays == 21 })
}

// 시나리오 5: 설치된 프린터에서 고르거나 IPP 주소를 넣고, 삭제는 확인 창을 거친다.
func TestBrowserPrinters(t *testing.T) {
	p := openPage(t, testDir(t), "en-US")
	p.waitJS(`printersLoaded`)
	p.click("#addPrinter")
	p.waitSaved()
	if !p.truth(`document.activeElement === document.querySelector('#printers li [data-field="name"]')`) {
		t.Error("추가한 프린터의 이름 칸으로 포커스가 가지 않음")
	}
	cfg := p.file()
	if len(cfg.Printers) != 1 || cfg.Printers[0].Route != config.RouteSpooler || cfg.Printers[0].Target != "거실 프린터" ||
		cfg.Printers[0].Name != "거실 프린터" {
		t.Fatalf("추가한 프린터: %+v", cfg.Printers)
	}
	if n := p.str(`String(document.querySelectorAll('#printers select[data-field="target"] option').length)`); n != "2" {
		t.Errorf("설치된 프린터 목록 %s개", n)
	}

	p.choose(`#printers li [data-field="route"]`, "ipp")
	p.typeInto(`#printers li input[data-field="target"]`, "printer")
	p.waitJS(`lastStatus && lastStatus.key.startsWith("Fix") && !saving && timer === null`)
	if msg := p.str(`document.querySelector('#printers li [data-err=".target"]').textContent`); !strings.Contains(msg, "ipp://") {
		t.Errorf("주소 오류 표시: %q", msg)
	}
	if got := p.file().Printers[0]; got.Route != config.RouteSpooler {
		t.Errorf("틀린 주소인데 경로가 바뀌어 저장됨: %+v", got)
	}
	p.typeInto(`#printers li input[data-field="target"]`, "ipp://192.168.45.131/ipp/print")
	p.waitSaved()
	if got := p.file().Printers[0]; got.Route != config.RouteIPP || got.Target != "ipp://192.168.45.131/ipp/print" {
		t.Fatalf("IPP 프린터: %+v", got)
	}

	p.click("#printers li button.remove")
	p.waitJS(`document.querySelector("#confirmRemove").open`)
	p.shot("confirm-remove")
	p.run(chromedp.KeyEvent(kb.Escape))
	p.waitJS(`!document.querySelector("#confirmRemove").open`)
	if n := p.str(`String(document.querySelectorAll("#printers li").length)`); n != "1" {
		t.Fatalf("Esc로 취소했는데 프린터 %s대", n)
	}
	p.click("#printers li button.remove")
	p.waitJS(`document.querySelector("#confirmRemove").open`)
	p.click(`#confirmRemove [data-close="remove"]`)
	p.waitSaved()
	if len(p.file().Printers) != 0 || !p.truth(`document.activeElement === document.querySelector("#addPrinter")`) {
		t.Errorf("삭제 뒤: 파일 %d대, 포커스 %s", len(p.file().Printers), p.str(`document.activeElement.id`))
	}
}

// 시나리오 6: 시스템 언어를 따르고, 바꾸면 바로 바뀌며 저장된다. 입력 오류 문구도 번역된다.
func TestBrowserLanguage(t *testing.T) {
	p := openPage(t, testDir(t), "en-US")
	if h := p.str(`document.querySelector("h1").textContent`); h != "PrinterCleaner settings" {
		t.Fatalf("영어 브라우저의 제목: %q", h)
	}
	p.choose("#language", "ko")
	p.waitSaved()
	if h := p.str(`document.querySelector("h1").textContent`); h != "PrinterCleaner 설정" {
		t.Errorf("한국어로 바꾼 제목: %q", h)
	}
	if s := p.str(`document.querySelector("#status").textContent`); s != "저장됨" {
		t.Errorf("상태 줄: %q", s)
	}
	if p.file().General.Language != "ko" {
		t.Error("언어가 저장되지 않음")
	}
	p.typeInto("#intervalDays", "0")
	p.waitJS(`document.querySelector("#err-intervalDays").textContent !== ""`)
	if msg := p.str(`document.querySelector("#err-intervalDays").textContent`); msg != "1~30 사이로 정하세요" {
		t.Errorf("오류 문구: %q", msg)
	}
	p.run(chromedp.Reload())
	p.waitReady()
	if h := p.str(`document.querySelector("h1").textContent`); h != "PrinterCleaner 설정" {
		t.Errorf("새로고침 뒤 제목: %q", h)
	}

	ko := openPage(t, testDir(t), "ko-KR")
	if h := ko.str(`document.querySelector("h1").textContent`); h != "PrinterCleaner 설정" {
		t.Errorf("한국어 브라우저에서 '시스템 언어'의 제목: %q", h)
	}
	ko.shot("korean")
}

// 시나리오 4: 색상표 설정을 바꾸면 미리보기와 예상 잉크가 바로 바뀌고, PDF로 받을 수 있다.
func TestBrowserPreview(t *testing.T) {
	p := openPage(t, testDir(t), "en-US")
	p.waitJS(`lastEstimate && document.querySelector("#previewImage").complete && document.querySelector("#previewImage").naturalWidth > 0`)
	if e := p.str(`document.querySelector("#estimate").textContent`); !strings.Contains(e, "10.0% of the page") {
		t.Errorf("보통의 예상 잉크: %q", e)
	}
	if w := p.str(`String(document.querySelector("#previewImage").naturalWidth)`); w != "1240" {
		t.Errorf("미리보기 폭 %s화소(A4 150dpi면 1240)", w)
	}
	p.click(`input[name="inkUsage"][value="heavy"]`)
	p.waitJS(`document.querySelector("#previewImage").src.includes("ink=heavy") && document.querySelector("#estimate").textContent.includes("20.0%")`)
	p.click("#addColor")
	p.waitJS(`document.querySelector("#previewImage").src.includes("extra=")`)
	if ct := p.str(`fetch(document.querySelector("#savePdf").href).then(r => r.headers.get("Content-Type"))`); ct != "application/pdf" {
		t.Errorf("PDF 받기: %q", ct)
	}
	p.click(`input[name="preset"][value="mono"]`)
	p.waitJS(`document.querySelector("#previewImage").src.includes("preset=mono")`)
	if !p.truth(`document.querySelector("#extraColorsBox").disabled`) {
		t.Error("흑백인데 추가 색을 고칠 수 있음")
	}
	p.waitSaved()
	if c := p.file().Chart; c.Preset != config.PresetMono || c.InkUsage != config.InkHeavy || len(c.ExtraColors) != 1 {
		t.Errorf("저장된 색상표 설정: %+v", c)
	}
}

// 시나리오 3: 다른 프로그램이 파일을 바꾸면 알리고, 다시 불러오거나 이 화면의 값을 유지할 수 있다.
func TestBrowserExternalChange(t *testing.T) {
	dir := testDir(t)
	p := openPage(t, dir, "en-US")
	writeExternal := func(days int) {
		other := config.Default()
		other.Schedule.IntervalDays = days
		data, _ := json.Marshal(other)
		os.WriteFile(filepath.Join(dir, "config.json"), data, 0o600)
	}

	writeExternal(9)
	p.exec(`await ping()`)
	p.waitJS(`document.querySelector('[data-notice="conflict"]')`)
	p.shot("conflict")
	p.click(`[data-notice="conflict"] button`) // 첫 단추: 파일 불러오기
	p.waitJS(`document.querySelector("#intervalDays").value === "9" && !document.querySelector('[data-notice="conflict"]')`)

	writeExternal(11)
	p.typeInto("#intervalDays", "4")
	p.waitJS(`document.querySelector('[data-notice="conflict"]') && !saving`)
	if p.file().Schedule.IntervalDays != 11 {
		t.Fatal("밖의 변경을 덮어씀")
	}
	p.click(`[data-notice="conflict"] button:nth-of-type(2)`) // 이 화면의 값 유지
	p.waitFile("주기 4", func(c config.Config) bool { return c.Schedule.IntervalDays == 4 })
	if _, err := os.Stat(filepath.Join(dir, "config.json.bak")); err != nil {
		t.Error("덮어쓴 파일의 사본이 없음")
	}
}

// 시나리오 3: 깨진 파일을 되살렸으면 한 번 알리고, 더 새 버전의 파일은 보기만 한다.
func TestBrowserLoadNotices(t *testing.T) {
	dir := testDir(t)
	os.MkdirAll(dir, 0o700)
	good, _ := json.Marshal(config.Default())
	os.WriteFile(filepath.Join(dir, "config.json.bak"), good, 0o600)
	os.WriteFile(filepath.Join(dir, "config.json"), []byte("{broken"), 0o600)
	p := openPage(t, dir, "en-US")
	if n := p.str(`document.querySelector('[data-notice="load"] p').textContent`); !strings.Contains(n, "last good copy") || !strings.Contains(n, ".broken-") {
		t.Errorf("되살림 알림: %q", n)
	}
	p.click(`[data-notice="load"] button`)
	p.waitJS(`!document.querySelector('[data-notice="load"]')`)
	p.run(chromedp.Reload())
	p.waitReady()
	if p.truth(`document.querySelector('[data-notice="load"]')`) {
		t.Error("알림이 두 번 나옴")
	}

	dir2 := testDir(t)
	os.MkdirAll(dir2, 0o700)
	newer := config.Default()
	newer.Version = config.CurrentVersion + 1
	data, _ := json.Marshal(newer)
	os.WriteFile(filepath.Join(dir2, "config.json"), data, 0o600)
	ro := openPage(t, dir2, "en-US")
	if !ro.truth(`document.querySelector("#intervalDays").disabled && document.querySelector("#addPrinter").disabled`) {
		t.Error("새 버전 파일인데 고칠 수 있음")
	}
	if ro.truth(`document.querySelector('[data-notice="load"] button')`) {
		t.Error("읽기 전용 알림을 닫을 수 있음")
	}
	ro.shot("read-only")
}

// 시나리오 7: 탭 순서가 화면 순서와 같고, 마우스 없이 조작된다.
func TestBrowserKeyboard(t *testing.T) {
	p := openPage(t, testDir(t), "en-US")
	p.waitJS(`printersLoaded`)
	p.click("#addPrinter")
	p.click("#addColor")
	p.waitSaved()

	n := evalJS[int](p, `(() => {
		const all = Array.from(document.querySelectorAll('a[href], button, input, select, textarea, details > summary, [tabindex]:not([tabindex="-1"])'));
		const vis = all.filter(e => !e.disabled && e.getClientRects().length > 0 && !e.closest('[hidden], dialog:not([open]), fieldset:disabled'));
		const exp = [], seen = new Set();
		for (const e of vis) {
			if (e.type === "radio") {
				if (seen.has(e.name)) continue;
				seen.add(e.name);
				const g = vis.filter(x => x.type === "radio" && x.name === e.name);
				exp.push(g.find(x => x.checked) || g[0]);
				continue;
			}
			exp.push(e);
		}
		exp.forEach((e, i) => e.dataset.order = i);
		// 탭을 화면 맨 위에서 시작하게 제목에 포커스를 두었다가 푼다(마지막으로 누른 자리에서 시작하지 않게)
		const h = document.querySelector("h1");
		h.tabIndex = -1;
		h.focus();
		h.blur();
		return exp.length;
	})()`)
	var got []string
	for i := 0; i < n*4 && len(got) < n; i++ {
		p.run(chromedp.KeyEvent(kb.Tab))
		o := p.str(`document.activeElement.dataset.order ?? "?"`)
		if len(got) == 0 || got[len(got)-1] != o { // 시각·날짜 칸은 안에서 시·분 사이를 Tab으로 옮겨 다닌다
			got = append(got, o)
		}
	}
	want := make([]string, n)
	for i := range want {
		want[i] = fmt.Sprint(i)
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("탭 순서\n받음 %v\n기대 %v", got, want)
	}

	// 키보드만으로: 체크 칸은 Space, 단추는 Enter
	p.run(chromedp.Focus(chromedp.CSS("#dateLabel")), chromedp.KeyEvent(" "))
	p.waitSaved()
	if p.file().Chart.DateLabel {
		t.Error("Space로 체크를 풀지 못함")
	}
	p.run(chromedp.Focus(chromedp.CSS("#addPrinter")), chromedp.KeyEvent(kb.Enter))
	p.waitSaved()
	if len(p.file().Printers) != 2 {
		t.Error("Enter로 프린터를 추가하지 못함")
	}
}

// 시나리오 7: 한글을 조합하는 동안에는 저장하지 않고(반쪽 글자가 저장되지 않게), Enter도 아무 일을 하지 않는다.
func TestBrowserKoreanComposition(t *testing.T) {
	p := openPage(t, testDir(t), "ko-KR")
	p.waitJS(`printersLoaded`)
	p.click("#addPrinter")
	p.waitSaved()
	p.exec(`window.__puts = [];
		const orig = window.fetch;
		window.fetch = (u, o) => { if (o && o.method === "PUT") window.__puts.push(JSON.parse(o.body)); return orig(u, o); }`)
	name := `#printers li [data-field="name"]`
	p.run(chromedp.Focus(chromedp.CSS(name)))
	p.exec(fmt.Sprintf(`document.querySelector(%q).value = ""`, name))
	for _, part := range []string{"ㄱ", "거", "걸", "거시", "거실"} {
		n := int64(len([]rune(part)))
		call(p, input.ImeSetComposition, input.ImeSetCompositionParams{Text: part, SelectionStart: n, SelectionEnd: n})
		time.Sleep(150 * time.Millisecond)
	}
	for _, typ := range []input.DispatchKeyEventType{input.DispatchKeyEventTypeRawKeyDown, input.DispatchKeyEventTypeKeyUp} {
		call(p, input.DispatchKeyEvent, input.DispatchKeyEventParams{Type: typ, Key: "Enter", Code: "Enter", WindowsVirtualKeyCode: 229})
	}
	time.Sleep(900 * time.Millisecond) // 자동 저장 대기(0.6초)보다 길게
	if n := p.str(`String(window.__puts.length)`); n != "0" {
		t.Errorf("조합 중에 저장 %s번: %s", n, p.str(`JSON.stringify(window.__puts.map(c => c.printers[0].name))`))
	}
	call(p, input.InsertText, input.InsertTextParams{Text: "거실"})
	p.waitSaved()
	if got := p.file().Printers[0].Name; got != "거실" {
		t.Errorf("저장된 이름 %q", got)
	}
	if v := p.str(fmt.Sprintf(`document.querySelector(%q).value`, name)); v != "거실" {
		t.Errorf("입력칸 %q", v)
	}
	if p.truth(`document.querySelector("#confirmRemove").open`) {
		t.Error("조합 중 Enter로 창이 열림")
	}
}

// 시나리오 7: 화면 배율 100%·150%·200%(1280화소 창)에서 가로로 넘치지 않는다.
func TestBrowserScaling(t *testing.T) {
	p := openPage(t, testDir(t), "ko-KR")
	p.waitJS(`printersLoaded`)
	p.click("#addPrinter")
	p.click("#addColor")
	p.waitSaved()
	for _, f := range []float64{1, 1.5, 2} {
		w := int64(1280 / f)
		call(p, emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: w, Height: int64(900 / f), DeviceScaleFactor: f})
		time.Sleep(200 * time.Millisecond)
		over := evalJS[[]string](p, `Array.from(document.querySelectorAll("body *")).filter(e => {
			const r = e.getBoundingClientRect();
			return r.width > 0 && (r.right > document.documentElement.clientWidth + 1 || r.left < -1);
		}).map(e => e.tagName + (e.id ? "#" + e.id : "") + "." + e.className)`)
		if len(over) > 0 || p.truth(`document.documentElement.scrollWidth > document.documentElement.clientWidth`) {
			t.Errorf("배율 %.0f%%: 가로로 넘침 %v", f*100, over)
		}
		p.shot(fmt.Sprintf("scale-%.0f", f*100))
	}
}

// 시나리오 1·5: "지금 한 장 인쇄"를 누르면 확인 창 없이 보내고, 기다리는 동안의 상태와 결과를 카드에 보인다.
// 인쇄는 가짜다(진짜 프린터로 보내지 않는다).
func TestBrowserPrintNow(t *testing.T) {
	fp := newFakePrinter()
	p := openPageWith(t, testDir(t), "ko-KR", Options{Print: fp.print})
	p.waitJS(`printersLoaded`)
	p.click("#addPrinter")
	p.waitSaved()
	disabled := `document.querySelector("#printers li .print-now").disabled`
	status := `document.querySelector("#printers li [data-print-status]").textContent`
	if p.truth(disabled) {
		t.Fatal("설치된 프린터인데 인쇄 단추가 꺼져 있음")
	}
	if !p.truth(`document.querySelector("#printers li [data-failing]").hidden`) {
		t.Error("실패한 적 없는 프린터에 연속 실패 경고가 보임")
	}
	p.click("#printers li .print-now")
	p.waitJS(status + `.includes("꺼져 있거나")`)
	// 전원을 끈 WSD 프린터는 "오프라인"이 아니라 작업 오류로만 보인다. 그때도 꺼져 있을 수 있다고 알려야 한다.
	if s := p.str(`queueText("error")`); !strings.Contains(s, "꺼져 있거나") {
		t.Errorf("작업 오류 문구: %q", s)
	}
	if !p.truth(disabled) || p.truth(`document.querySelector("#confirmRemove").open`) {
		t.Error("인쇄 중에 단추가 켜져 있거나 확인 창이 뜸")
	}
	p.shot("print-waiting")
	fp.release <- printer.Result{Status: printer.StatusSent}
	p.waitJS(status + `.includes("프린터로 보냈습니다")`)
	if p.truth(disabled) {
		t.Error("인쇄가 끝났는데 단추가 꺼져 있음")
	}
	if reqs := fp.requests(); len(reqs) != 1 || reqs[0].Printer.Target != "거실 프린터" {
		t.Errorf("보낸 요청: %+v", reqs)
	}

	// IPP는 아직 인쇄하지 않는다: 단추가 꺼지고 이유가 보인다.
	p.choose(`#printers li [data-field="route"]`, "ipp")
	if !p.truth(disabled) || p.truth(`document.querySelector("#printers li [data-print-unsupported]").hidden`) {
		t.Error("IPP인데 인쇄 단추가 켜져 있거나 안내가 없음")
	}
}

// T-013: 설치된 프린터는 "프린터 관리 열기"로 인쇄 기본 설정 창을 열고, 주소를 아는 프린터는 웹 페이지 링크가 보인다.
// 창은 가짜로 연다(사용자 화면에 진짜 창을 띄우지 않는다).
func TestBrowserPrinterTools(t *testing.T) {
	ft := &fakeTools{}
	p := openPageWith(t, testDir(t), "ko-KR", Options{OpenPreferences: ft.open})
	p.waitJS(`printersLoaded`)
	p.click("#addPrinter")
	p.waitSaved()
	q := func(sel string) string { return `document.querySelector("#printers li ` + sel + `")` }
	if p.truth(q(".open-tools")+`.hidden`) || !p.truth(q(".web-page")+`.hidden`) {
		t.Fatal("WSD 프린터: 관리 단추가 없거나 웹 페이지 링크가 보임")
	}
	// 청소 안내는 관리 창과 웹 페이지를 모두 가리킨다(드라이버 창에 청소가 없는 프린터가 있다).
	if s := p.str(`document.querySelector("#printers li > p.hint:last-of-type").textContent`); !strings.Contains(s, "프린터 관리 창이나 프린터 웹 페이지에서 헤드 청소") {
		t.Errorf("청소 안내: %q", s)
	}
	p.click("#printers li .open-tools")
	p.waitJS(q("[data-tools-status]") + `.textContent.includes("프린터 관리 창을 열었습니다")`)
	if got := ft.names(); len(got) != 1 || got[0] != "거실 프린터" {
		t.Errorf("열려고 한 프린터: %v", got)
	}

	p.choose(`#printers li select[data-field="target"]`, "Office Laser")
	p.waitJS(`!` + q(".web-page") + `.hidden`)
	if p.str(q("[data-tools-status]")+`.textContent`) != "" {
		t.Error("프린터를 바꿨는데 앞 프린터의 \"열었습니다\"가 남음")
	}
	if h := p.str(q(".web-page") + `.href`); h != "http://192.168.0.20/" {
		t.Errorf("TCP/IP 포트 프린터 웹 페이지: %q", h)
	}
	if !p.truth(q(".web-page")+`.target === "_blank"`) || !p.truth(q(".web-page")+`.rel.includes("noreferrer")`) {
		t.Error("웹 페이지 링크가 새 탭·리퍼러 없음이 아님")
	}

	p.choose(`#printers li [data-field="route"]`, "ipp")
	p.typeInto(`#printers li input[data-field="target"]`, "ipp://192.168.45.131/ipp/print")
	p.waitJS(q(".web-page") + `.href === "http://192.168.45.131/"`)
	if !p.truth(q(".open-tools") + `.hidden`) {
		t.Error("IPP 프린터에 인쇄 기본 설정 단추가 보임")
	}
	p.typeInto(`#printers li input[data-field="target"]`, "ipps://[fe80::1]:631/ipp/print")
	p.waitJS(q(".web-page") + `.href === "https://[fe80::1]/"`)

	// 색상표 보는 법: 키보드로 펼친다.
	if p.truth(`document.querySelector(".guide").open`) {
		t.Error("보는 법이 처음부터 펼쳐져 있음")
	}
	p.run(chromedp.Focus(chromedp.CSS(".guide summary")), chromedp.KeyEvent(kb.Enter))
	p.waitJS(`document.querySelector(".guide").open`)
	if !p.truth(`document.querySelector(".guide").textContent.includes("가는 흰 줄")`) {
		t.Error("보는 법 내용이 한국어가 아님")
	}
	p.shot("printer-tools")
}

// ⑥ 시나리오 2: 기록 구역은 최근 기록을 새것부터 보이고, 프린터 카드는 마지막으로 보낸 때를 보인다. 기록이 없으면 안내한다.
func TestBrowserHistory(t *testing.T) {
	empty := openPage(t, testDir(t), "ko-KR")
	if !empty.truth(`!document.querySelector("#historyEmpty").hidden && document.querySelector("#historyTable").hidden`) {
		t.Error("기록이 없는데 표가 보이거나 안내가 없음")
	}

	sent := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	failed := time.Date(2026, 12, 8, 10, 0, 0, 0, time.Local)
	dir := testDir(t)
	store := config.NewStore(dir)
	cfg, _, _ := store.Load()
	p := config.NewPrinter()
	p.ID, p.Name, p.Route, p.Target = "p1", "거실", config.RouteSpooler, "거실 프린터"
	cfg.Printers = []config.Printer{p}
	store.Save(cfg)
	pg := openPageWith(t, dir, "ko-KR", Options{
		History: func(limit int) ([]history.Entry, error) {
			return []history.Entry{
				{Time: failed, PrinterID: "p1", Printer: "거실", Trigger: "scheduled", Result: "timedOut"},
				{Time: sent, PrinterID: "p1", Printer: "거실", Trigger: "manual", Result: "sent", Round: 1},
			}, nil
		},
		LastSent: func() map[string]time.Time { return map[string]time.Time{"p1": sent} },
		Failing: func() map[string]Failing {
			return map[string]Failing{"p1": {Streak: 2, At: failed, Result: "timedOut", Detail: "error"}}
		},
	})
	pg.waitJS(`document.querySelectorAll("#historyTable tbody tr").length === 2`)
	first := pg.str(`document.querySelector("#historyTable tbody tr").textContent`)
	second := pg.str(`document.querySelectorAll("#historyTable tbody tr")[1].textContent`)
	if !strings.Contains(first, "예약") || !strings.Contains(first, "너무 오래") || !strings.Contains(second, "지금 인쇄") || !strings.Contains(second, "보냄") {
		t.Errorf("기록 줄: %q / %q", first, second)
	}
	if !pg.truth(`document.querySelector("#historyTable tbody tr td:last-child").className === "result-timedOut"`) {
		t.Error("실패 줄 표시가 없음")
	}
	if s := pg.str(`document.querySelector("#printers li [data-last-sent]").textContent`); !strings.Contains(s, "마지막으로 프린터에 보낸 때") {
		t.Errorf("마지막으로 보낸 때: %q", s)
	}
	// T-023 시나리오 6: 연속 실패 중인 프린터 카드에 횟수와 마지막 실패 이유를 보인다
	warn := `document.querySelector("#printers li [data-failing]")`
	if s := pg.str(warn + `.textContent`); pg.truth(warn+`.hidden`) || !strings.Contains(s, "2번 연속 인쇄하지 못했습니다") || !strings.Contains(s, "너무 오래") {
		t.Errorf("연속 실패 경고: %q", s)
	}
	pg.shot("history")
}
