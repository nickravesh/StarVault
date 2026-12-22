// Command wailscheck runs the Wails v3 integration checklist (ADR-002) on the
// machine it runs on, without anyone at the keyboard, and writes the results.
// CI runs it on macOS, Windows and Ubuntu; see docs/redesign/assumptions.md §7.
//
//	go run ./tools/wailscheck -out results.json [-summary summary.md]
//
// It exits 1 if a required check fails. Checks that need a person (a real
// drag from a browser, clicking through a folder dialog, seeing the tray
// icon) are listed as manual.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/icons"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

//go:embed assets
var assets embed.FS

const uniqueID = "com.starvault.wailscheck"

var (
	start    = time.Now()
	appStart time.Time // when app.Run was called
)

func main() {
	out := flag.String("out", "", "write the results as JSON to this file (required)")
	summary := flag.String("summary", "", "also write a Markdown summary to this file")
	second := flag.Bool("second", false, "internal: act as the second instance")
	timeout := flag.Duration("timeout", 2*time.Minute, "give up after this long")
	flag.Parse()
	if *second {
		runSecond()
		return
	}
	if *out == "" {
		flag.Usage()
		os.Exit(2)
	}

	r := newResults()
	var once sync.Once
	exitCode := 0
	finish := func() int { // writes the results once, and returns the exit code
		once.Do(func() {
			r.finish()
			if err := r.write(*out, *summary); err != nil {
				log.Print(err)
				exitCode = 1
				return
			}
			fmt.Print(r.markdown())
			if r.failed() {
				exitCode = 1
			}
		})
		return exitCode
	}
	time.AfterFunc(*timeout, func() {
		r.check("finished in time", true, false, fmt.Sprintf("gave up after %s", *timeout))
		os.Exit(finish())
	})

	tmp, err := os.MkdirTemp("", "wailscheck-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(tmp)
	rows := &Rows{}
	rows.setup(r, filepath.Join(tmp, "index.db"))
	defer rows.close()

	readme := &readmeCheck{}
	secondSeen := make(chan struct{}, 1)
	app := application.New(application.Options{
		Name:     "StarVault checklist",
		Logger:   slog.New(&logCapture{r: r}),
		LogLevel: slog.LevelWarn,
		Services: []application.Service{application.NewService(rows)},
		Assets:   application.AssetOptions{Handler: readme.wrap(application.AssetFileServerFS(assets))},
		Mac:      application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: false},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: uniqueID,
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				select {
				case secondSeen <- struct{}{}:
				default:
				}
			},
		},
	})

	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "StarVault checklist", Width: 900, Height: 640, URL: "/index.html",
	})
	closeHooks := 0
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		closeHooks++
		win.Hide()
		e.Cancel()
	})

	tray := app.SystemTray.New()
	if runtime.GOOS == "darwin" {
		tray.SetTemplateIcon(icons.SystrayMacTemplate)
	} else {
		tray.SetIcon(icons.SystrayLight).SetDarkModeIcon(icons.SystrayDark)
	}
	tray.SetTooltip("StarVault checklist")
	menu := app.NewMenu()
	menu.Add("Show").OnClick(func(*application.Context) { win.Show() })
	menu.Add("Quit").OnClick(func(*application.Context) { app.Quit() })
	tray.SetMenu(menu)

	pageReady := make(chan time.Duration, 1)
	jsDone := make(chan map[string]any, 1)
	app.Event.On("checklist:ready", func(*application.CustomEvent) {
		select {
		case pageReady <- time.Since(appStart):
		default:
		}
	})
	app.Event.On("checklist:done", func(e *application.CustomEvent) {
		b, _ := json.Marshal(e.Data)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		select {
		case jsDone <- m:
		default:
		}
	})

	// Wails may end the process as it quits, so the results are written
	// first, and a failure exits with 1 straight away.
	go func() {
		defer func() {
			if code := finish(); code != 0 {
				os.Exit(code)
			}
			app.Quit()
		}()

		select {
		case d := <-pageReady:
			r.check("page loaded and talks to Go", true, true, fmt.Sprintf("first script %d ms after the app started", d.Milliseconds()))
			r.metric("startup_to_page_ms", d.Milliseconds())
		case <-time.After(45 * time.Second):
			r.check("page loaded and talks to Go", true, false, "the page never reported in")
			return
		}
		r.check("tray icon with a menu", false, true, "created; whether it shows depends on the desktop (manual)")

		// Single instance: a second launch should exit and be reported here.
		checkSecondInstance(r, secondSeen)

		// Notifications: start the service; send one only on a CI runner.
		checkNotifications(r, app)

		// Launch at login: toggle it only on a throwaway CI machine.
		checkAutostart(r, app)

		// Hide on close.
		application.InvokeSync(func() { win.Close() })
		time.Sleep(500 * time.Millisecond)
		hidden := !win.IsVisible()
		application.InvokeSync(func() { win.Show() })
		time.Sleep(500 * time.Millisecond)
		shown := win.IsVisible()
		r.check("hide on close", true, hidden && shown && closeHooks == 1,
			fmt.Sprintf("hidden after close: %v; shown again: %v; close hooks: %d", hidden, shown, closeHooks))

		// The page's own checks: sandboxed frame, drop handler, the list.
		select {
		case m := <-jsDone:
			r.page(m)
			readme.report(r, m)
		case <-time.After(60 * time.Second):
			r.check("page checks finished", true, false, "the page didn't finish its checks")
		}
	}()

	appStart = time.Now()
	if err := app.Run(); err != nil {
		r.check("app ran", true, false, err.Error())
	}
	os.Exit(finish())
}

// runSecond is the second launch. Wails should hand it to the first
// instance and exit; if it gets as far as running, that's a failure.
func runSecond() {
	app := application.New(application.Options{
		Name:           "StarVault checklist (second)",
		SingleInstance: &application.SingleInstanceOptions{UniqueID: uniqueID},
	})
	app.Window.New()
	go func() {
		time.Sleep(3 * time.Second)
		app.Quit()
	}()
	_ = app.Run()
	os.Exit(3) // ran as an independent instance
}

func checkSecondInstance(r *results, seen <-chan struct{}) {
	self, err := os.Executable()
	if err != nil {
		r.check("single instance", true, false, err.Error())
		return
	}
	cmd := exec.Command(self, "-second")
	t0 := time.Now()
	if err := cmd.Start(); err != nil {
		r.check("single instance", true, false, err.Error())
		return
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	var exitErr error
	gotExit, gotSeen := false, false
	deadline := time.After(15 * time.Second)
	for !(gotExit && gotSeen) {
		select {
		case exitErr = <-exited:
			gotExit = true
		case <-seen:
			gotSeen = true
		case <-deadline:
			_ = cmd.Process.Kill()
			r.check("single instance", true, false, fmt.Sprintf("second launch exited: %v; reported to the first: %v", gotExit, gotSeen))
			return
		}
	}
	code := 0
	var ee *exec.ExitError
	if errors.As(exitErr, &ee) {
		code = ee.ExitCode()
	}
	r.check("single instance", true, code == 0,
		fmt.Sprintf("the second launch exited (code %d) after %d ms and was reported to the first", code, time.Since(t0).Milliseconds()))
}

func checkNotifications(r *results, app *application.App) {
	ns := notifications.New()
	if err := ns.ServiceStartup(app.Context(), application.ServiceOptions{}); err != nil {
		r.check("notifications", false, false, "service didn't start: "+err.Error())
		return
	}
	defer ns.ServiceShutdown()
	if os.Getenv("CI") != "true" || runtime.GOOS == "darwin" {
		r.check("notifications", false, true, "service started; nothing sent (only on Windows and Linux CI runners, to avoid a permission prompt)")
		return
	}
	err := ns.SendNotification(notifications.NotificationOptions{ID: "wailscheck", Title: "StarVault checklist", Body: "Notification test"})
	if err != nil {
		r.check("notifications", false, false, "service started; sending failed: "+err.Error())
		return
	}
	r.check("notifications", false, true, "service started and a notification was sent (whether it showed is a manual check)")
}

func checkAutostart(r *results, app *application.App) {
	if os.Getenv("CI") != "true" {
		r.check("launch at login", false, true, "not toggled outside CI, so this machine's login items are left alone")
		return
	}
	am := app.Autostart
	if err := am.Enable(); err != nil {
		r.check("launch at login", false, false, "enable: "+err.Error())
		return
	}
	on, err1 := am.IsEnabled()
	err2 := am.Disable()
	off, err3 := am.IsEnabled()
	ok := on && !off && err1 == nil && err2 == nil && err3 == nil
	r.check("launch at login", false, ok, fmt.Sprintf("enabled: %v, then disabled: %v (errors: %v, %v, %v)", on, !off, err1, err2, err3))
}

// logCapture records Wails' own warnings and errors in the results.
type logCapture struct {
	r     *results
	attrs []slog.Attr
}

func (h *logCapture) Enabled(_ context.Context, l slog.Level) bool { return l >= slog.LevelWarn }
func (h *logCapture) Handle(_ context.Context, rec slog.Record) error {
	var b strings.Builder
	b.WriteString(rec.Level.String() + ": " + rec.Message)
	rec.Attrs(func(a slog.Attr) bool {
		b.WriteString(" " + a.String())
		return true
	})
	h.r.log(b.String())
	log.Print(b.String())
	return nil
}
func (h *logCapture) WithAttrs(as []slog.Attr) slog.Handler { return h }
func (h *logCapture) WithGroup(string) slog.Handler         { return h }

// results collects checks and metrics; it's safe for concurrent use.
type results struct {
	mu      sync.Mutex
	OS      string         `json:"os"`
	Started time.Time      `json:"started"`
	Checks  []check        `json:"checks"`
	Metrics map[string]any `json:"metrics"`
	Manual  []string       `json:"manual"`
	Log     []string       `json:"wailsLog"`
	Page    map[string]any `json:"page"`
}

type check struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
	Pass     bool   `json:"pass"`
	Detail   string `json:"detail"`
}

func newResults() *results {
	return &results{
		OS: runtime.GOOS + "/" + runtime.GOARCH, Started: time.Now().UTC(), Metrics: map[string]any{},
		Manual: []string{
			"a real drag of a URL from a browser onto the window",
			"choosing a folder in the native dialog",
			"seeing the tray icon and using its menu",
			"seeing the notification",
		},
	}
}

func (r *results) check(name string, required, pass bool, detail string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Checks = append(r.Checks, check{name, required, pass, detail})
	log.Printf("check %q pass=%v: %s", name, pass, detail)
}

func (r *results) metric(name string, v any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Metrics[name] = v
}

func (r *results) log(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.Log) < 50 {
		r.Log = append(r.Log, s)
	}
}

// page turns the page's report into checks.
func (r *results) page(m map[string]any) {
	r.mu.Lock()
	r.Page = m
	r.mu.Unlock()
	num := func(k string) float64 { f, _ := m[k].(float64); return f }
	str := func(k string) string { s, _ := m[k].(string); return s }
	r.metric("webview", str("userAgent"))

	ran, _ := m["frameScriptRan"].(bool)
	reach, _ := m["frameReachable"].(bool)
	r.check("sandboxed frame has no script and no bridge", true, !ran && !reach,
		fmt.Sprintf("script ran: %v; parent could reach its document: %v", ran, reach))

	r.check("drop handler gets a URL", true, str("dropped") == "https://github.com/charmbracelet/bubbletea",
		fmt.Sprintf("received %q as %s (a synthetic drop; a real drag is manual)", str("dropped"), str("dropTypes")))

	first := num("firstRowsMs")
	r.check("10,000-row list shows its first rows", true, first > 0 && first < 1000, fmt.Sprintf("%.0f ms", first))
	r.metric("first_rows_ms", first)
	for _, k := range []string{"scrollFrames", "scrollP50Ms", "scrollP95Ms", "scrollMaxMs", "longFrames"} {
		r.metric(k, m[k])
	}
	p95 := num("scrollP95Ms")
	r.check("10,000-row list scrolls smoothly", false, p95 > 0 && p95 <= 34,
		fmt.Sprintf("frame p50 %.0f ms, p95 %.0f ms, %v frames over 50 ms (CI machines have no GPU, so this is a rough guide)", num("scrollP50Ms"), p95, m["longFrames"]))
}

func (r *results) finish() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Metrics["total_ms"] = time.Since(start).Milliseconds()
}

func (r *results) failed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.Checks {
		if c.Required && !c.Pass {
			return true
		}
	}
	return false
}

func (r *results) write(out, summary string) error {
	r.mu.Lock()
	b, err := json.MarshalIndent(r, "", "  ")
	r.mu.Unlock()
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, b, 0o644); err != nil {
		return err
	}
	if summary != "" {
		return os.WriteFile(summary, []byte(r.markdown()), 0o644)
	}
	return nil
}

func (r *results) markdown() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "Wails checklist on %s\n", r.OS)
	if ua, _ := r.Metrics["webview"].(string); ua != "" {
		fmt.Fprintf(&b, "webview: %s\n", ua)
	}
	for _, c := range r.Checks {
		mark := "PASS"
		if !c.Pass {
			mark = "FAIL"
			if !c.Required {
				mark = "WARN"
			}
		}
		fmt.Fprintf(&b, "%s  %s: %s\n", mark, c.Name, c.Detail)
	}
	for _, k := range []string{"sqlite_insert_10k_ms", "find_worst_ms", "find_page_ms", "startup_to_page_ms", "total_ms"} {
		if v, ok := r.Metrics[k]; ok {
			fmt.Fprintf(&b, "%s: %v\n", k, v)
		}
	}
	if len(r.Log) > 0 {
		fmt.Fprintf(&b, "Wails warnings: %s\n", strings.Join(r.Log, " | "))
	}
	fmt.Fprintf(&b, "Manual: %s\n", strings.Join(r.Manual, "; "))
	return b.String()
}
