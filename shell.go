package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"starvault/core/domain"
	"starvault/core/vault"
)

// The shell keeps StarVault working with its window closed (spec §2, §3.1):
// a tray menu with the summary line, closing that hides instead of quits,
// the first-close question, start at login, and system notifications.

// eventFirstClose asks the window to show the first-close sheet.
const eventFirstClose = "shell:firstClose"

func init() {
	application.RegisterEvent[bool](eventFirstClose)
}

// autostarter registers StarVault to start at login.
type autostarter interface {
	Enable() error
	Disable() error
}

// ShellInfo tells the window what the shell can do here.
type ShellInfo struct {
	// HasTray is false on Linux desktops without a tray host (assumption
	// P2); closing the window then minimises it instead of hiding it.
	HasTray bool `json:"hasTray"`
}

type shell struct {
	app       *application.App
	win       *application.WebviewWindow
	vs        *VaultService
	autostart autostarter
	hasTray   bool
	quitting  atomic.Bool

	tray                 *application.SystemTray
	menu                 *application.Menu
	line, update, resume *application.MenuItem
	lastLine, lastIcon   string
	refreshing           atomic.Bool
}

// newShell wires the tray and the window's close button. Call before Run.
func newShell(app *application.App, win *application.WebviewWindow, vs *VaultService, auto autostarter) *shell {
	sh := &shell{app: app, win: win, vs: vs, autostart: auto, hasTray: trayHostAvailable()}
	vs.shell = sh
	app.Menu.Set(sh.appMenu())
	sh.contextMenus()
	if sh.hasTray {
		sh.buildTray()
	} else {
		log.Printf("no tray host found: closing the window minimises it")
	}
	// Wails closes every window while it shuts down, however the quit
	// started (the Dock, logging out): those closes must go through.
	app.OnShutdown(func() { sh.quitting.Store(true) })
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if sh.quitting.Load() {
			return
		}
		e.Cancel()
		sh.closeRequested()
	})
	// Clicking the Dock icon brings the window back.
	app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) { sh.show() })
	return sh
}

// closeRequested decides what the close button does: ask the first time,
// then keep updating in the background or quit, as the user chose.
func (sh *shell) closeRequested() {
	st := sh.vs.svc.Settings()
	switch {
	case !sh.vs.svc.HasVault():
		sh.quit() // nothing to keep up to date yet
	case st.KeepRunning == nil:
		sh.show()
		sh.app.Event.Emit(eventFirstClose, true)
	case *st.KeepRunning:
		sh.hide()
	default:
		sh.quit()
	}
}

func (sh *shell) show() {
	sh.win.Show()
	sh.win.Focus()
}

func (sh *shell) hide() {
	if sh.hasTray {
		sh.win.Hide()
	} else {
		sh.win.Minimise()
	}
}

func (sh *shell) quit() {
	sh.quitting.Store(true)
	sh.app.Quit()
}

// applyAutostart makes the OS registration match the setting. Failures are
// logged: the setting stays, and the next change tries again.
func (sh *shell) applyAutostart(on bool) {
	var err error
	if on {
		err = sh.autostart.Enable()
	} else {
		err = sh.autostart.Disable()
	}
	if err != nil {
		log.Printf("start at login: %v", err)
	}
}

func (sh *shell) buildTray() {
	m := application.NewMenu()
	sh.line = m.Add("StarVault").SetEnabled(false)
	m.AddSeparator()
	m.Add("Open StarVault").OnClick(func(*application.Context) { sh.show() })
	sh.update = m.Add("Update now").OnClick(func(*application.Context) {
		go func() {
			if prob := sh.vs.svc.UpdateNow(context.Background(), nil); prob != nil {
				log.Printf("update now: %s", prob.Sentence)
			}
		}()
	})
	sh.resume = m.Add("Resume updates").OnClick(func(*application.Context) {
		go sh.vs.svc.Resume(context.Background())
	})
	p := m.AddSubmenu("Pause updates")
	for _, c := range pauseChoices {
		choice := c.choice
		p.Add(c.label).OnClick(func(*application.Context) {
			go sh.vs.svc.Pause(context.Background(), choice)
		})
	}
	m.AddSeparator()
	m.Add("Quit StarVault").OnClick(func(*application.Context) { sh.quit() })
	sh.menu = m

	sh.tray = sh.app.SystemTray.New()
	sh.tray.SetMenu(m)
	sh.tray.SetTooltip("StarVault")
	sh.tray.OnDoubleClick(sh.show)
	sh.setIcon(trayNormal)
	sh.refresh()
}

// watch keeps the tray current as the vault changes.
func (sh *shell) watch(svc *vault.Service) {
	if !sh.hasTray {
		return
	}
	svc.Subscribe(func(e vault.Event) {
		if e.Change != nil && sh.refreshing.CompareAndSwap(false, true) {
			go func() {
				time.Sleep(200 * time.Millisecond) // one refresh per burst of changes
				sh.refreshing.Store(false)
				sh.refresh()
			}()
		}
	})
	// The summary says "checked 12 min ago" and pauses end on their own.
	go func() {
		for range time.Tick(time.Minute) {
			sh.refresh()
		}
	}()
}

// refresh updates the tray's summary line, menu and icon.
func (sh *shell) refresh() {
	if sh.tray == nil || sh.vs.svc == nil {
		return
	}
	sum, prob := sh.vs.svc.Summary(context.Background())
	now := time.Now()
	line, icon := "Not set up yet", trayNormal
	hasVault := prob == nil
	paused := hasVault && now.Before(sum.PausedUntil)
	if hasVault {
		line, icon = trayLine(sum, now), trayIconFor(sum, now)
	}
	if line == sh.lastLine && icon == sh.lastIcon {
		return
	}
	sh.lastLine = line
	application.InvokeAsync(func() {
		sh.line.SetLabel(line)
		sh.update.SetEnabled(hasVault)
		sh.resume.SetHidden(!paused)
		sh.menu.Update()
		sh.tray.SetTooltip("StarVault · " + line)
		if icon != sh.lastIcon {
			sh.setIcon(icon)
		}
	})
}

func (sh *shell) setIcon(kind string) {
	sh.lastIcon = kind
	tmpl, color := trayIcons(kind)
	if isMac {
		sh.tray.SetTemplateIcon(tmpl)
	} else {
		sh.tray.SetIcon(color)
	}
}

// trayLine is the summary line, short enough for a menu (spec §4).
func trayLine(sum vault.Summary, now time.Time) string {
	c := sum.Counts
	attention := c.ByStatus[domain.StatusNeedsOK] + c.ByStatus[domain.StatusCantUpdate]
	switch {
	case now.Before(sum.PausedUntil):
		if sum.PausedUntil.Year() >= 9999 {
			return "Paused until you resume"
		}
		if sum.PausedUntil.Sub(now) > 20*time.Hour {
			return "Paused until " + sum.PausedUntil.Local().Format("Mon 15:04")
		}
		return "Paused until " + sum.PausedUntil.Local().Format("15:04")
	case sum.Offline:
		return "Offline · updates resume when you're back online"
	case sum.Problem != nil && sum.Problem.Code == domain.CodeDiskMargin:
		return sum.Problem.Sentence
	case c.Total == 0:
		return "No repos yet"
	case c.ToDownload > 0:
		// Routine updates make kept repos busy for a moment; only repos with
		// no copy yet make this a downloading line.
		line := fmt.Sprintf("%s of %s safe", count(c.Total-c.ToDownload-attention), count(c.Total))
		if n := min(len(sum.Active), c.ToDownload); n > 0 {
			line += fmt.Sprintf(" · downloading %d", n)
		}
		return line
	case attention > 0:
		return fmt.Sprintf("All safe except %d", attention)
	default:
		return fmt.Sprintf("%s repos · all safe", count(c.Total))
	}
}

func trayIconFor(sum vault.Summary, now time.Time) string {
	c := sum.Counts
	switch {
	case now.Before(sum.PausedUntil) || (sum.Problem != nil && sum.Problem.Code == domain.CodeDiskMargin):
		return trayPaused
	case c.ByStatus[domain.StatusNeedsOK]+c.ByStatus[domain.StatusCantUpdate] > 0:
		return trayAttention
	default:
		return trayNormal
	}
}

// count formats a number with thousands separators: 1,287.
func count(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// osNotifier sends system notifications. It starts the platform service on
// first use, so a build that can't notify (an unbundled macOS build, a
// Linux session without a notification daemon) just logs. On macOS the
// system asks the user once, the first time StarVault has something to say.
type osNotifier struct {
	once sync.Once
	svc  *notifications.NotificationService
	err  error
	seq  atomic.Int64
}

func (n *osNotifier) Notify(title, body string) error {
	n.once.Do(func() {
		svc := notifications.New()
		if err := svc.ServiceStartup(context.Background(), application.ServiceOptions{}); err != nil {
			n.err = err
			return
		}
		if ok, err := svc.CheckNotificationAuthorization(); err == nil && !ok {
			if ok, err = svc.RequestNotificationAuthorization(); err != nil || !ok {
				n.err = errors.New("notifications aren't allowed")
				return
			}
		}
		n.svc = svc
	})
	if n.svc == nil {
		return fmt.Errorf("notifications unavailable: %w", n.err)
	}
	return n.svc.SendNotification(notifications.NotificationOptions{
		ID: fmt.Sprintf("starvault-%d-%d", time.Now().Unix(), n.seq.Add(1)), Title: title, Body: body,
	})
}
