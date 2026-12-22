package main

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"

	"starvault/core/platform"
	"starvault/core/vault"
)

// eventCommand asks the window to run a menu command ("settings", "copyPath",
// "removeSelected", …; command() in Library.svelte lists them). The window
// also handles the same shortcuts itself where there's no native menu.
const eventCommand = "shell:command"

func init() {
	application.RegisterEvent[string](eventCommand)
}

// appMenu replaces Wails' default menu, whose View ▸ Reload would take ⌘R
// from Update now (spec §2: ⌘R updates the selection, ⇧⌘R the vault). On
// Windows the window shows no menu bar; the window handles the shortcuts.
func (sh *shell) appMenu() *application.Menu {
	command := sh.command
	m := application.NewMenu()

	quit := func(*application.Context) { sh.quit() }
	if isMac {
		app := m.AddSubmenu("StarVault")
		app.AddRole(application.About)
		app.AddSeparator()
		app.Add("Settings…").SetAccelerator("CmdOrCtrl+,").OnClick(command("settings"))
		app.AddSeparator()
		app.AddRole(application.ServicesMenu)
		app.AddSeparator()
		app.AddRole(application.Hide)
		app.AddRole(application.HideOthers)
		app.AddRole(application.UnHide)
		app.AddSeparator()
		app.Add("Quit StarVault").SetAccelerator("CmdOrCtrl+q").OnClick(quit)
	}
	file := m.AddSubmenu("File")
	file.Add("Add Repos…").SetAccelerator("CmdOrCtrl+n").OnClick(command("addRepos"))
	file.Add("Add GitHub Profile…").SetAccelerator("CmdOrCtrl+Shift+n").OnClick(command("addProfile"))
	if !isMac {
		file.AddSeparator()
		file.Add("Settings…").SetAccelerator("CmdOrCtrl+,").OnClick(command("settings"))
		file.AddSeparator()
		file.Add("Quit StarVault").SetAccelerator("CmdOrCtrl+q").OnClick(quit)
	}

	// The Edit menu, but with our own Select All: the built-in one never
	// reaches the window, so ⌘A couldn't select every repo.
	edit := m.AddSubmenu("Edit")
	edit.AddRole(application.Undo)
	edit.AddRole(application.Redo)
	edit.AddSeparator()
	edit.AddRole(application.Cut)
	edit.AddRole(application.Copy)
	edit.AddRole(application.Paste)
	edit.AddRole(application.Delete)
	edit.Add("Select All").SetAccelerator("CmdOrCtrl+a").OnClick(command("selectAll"))

	repo := m.AddSubmenu("Repo")
	repo.Add("Open").OnClick(command("open"))
	repo.Add("Show in " + platform.SystemOpener.Name).SetAccelerator("CmdOrCtrl+OptionOrAlt+r").OnClick(command("reveal"))
	repo.Add("Open in Terminal").SetAccelerator("CmdOrCtrl+OptionOrAlt+t").OnClick(command("openTerminal"))
	repo.Add("Open on GitHub").OnClick(command("openOnGitHub"))
	repo.AddSeparator()
	repo.Add("Copy Path").SetAccelerator("CmdOrCtrl+OptionOrAlt+c").OnClick(command("copyPath"))
	repo.Add("Copy GitHub URL").SetAccelerator("CmdOrCtrl+Shift+c").OnClick(command("copyURL"))
	repo.AddSeparator()
	repo.Add("Update Now").SetAccelerator("CmdOrCtrl+r").OnClick(command("updateSelected"))
	repo.Add("Update Everything Now").SetAccelerator("CmdOrCtrl+Shift+r").OnClick(command("updateAll"))
	repo.AddSeparator()
	repo.Add("Remove").SetAccelerator("CmdOrCtrl+Backspace").OnClick(command("removeSelected"))
	repo.AddSeparator()
	pause := repo.AddSubmenu("Pause Updates")
	for _, c := range pauseChoices {
		choice := c.choice
		pause.Add(c.label).OnClick(func(*application.Context) { go sh.vs.svc.Pause(context.Background(), choice) })
	}
	repo.Add("Resume Updates").OnClick(func(*application.Context) { go sh.vs.svc.Resume(context.Background()) })

	view := m.AddSubmenu("View")
	view.Add("Activity").SetAccelerator("CmdOrCtrl+y").OnClick(command("activity"))
	view.Add("Removed").OnClick(command("removed"))
	view.Add("README Preview").OnClick(command("readme"))
	view.AddSeparator()
	view.AddRole(application.ToggleFullscreen)

	m.AddRole(application.WindowMenu)

	help := m.AddSubmenu("Help")
	help.Add("Verify Vault Now").OnClick(command("verifyVault"))
	help.Add("Rebuild Index…").OnClick(command("rebuildIndex"))
	help.AddSeparator()
	help.Add("Export Activity…").OnClick(command("exportActivity"))
	help.Add("Copy Diagnostics…").OnClick(command("diagnostics"))
	return m
}

// command returns a menu action that runs a command in the window.
func (sh *shell) command(name string) func(*application.Context) {
	return func(*application.Context) {
		sh.show()
		sh.app.Event.Emit(eventCommand, name)
	}
}

// Context menus of the library's rows. Each row names the one it wants in
// its --custom-contextmenu style (RepoList.svelte).
const (
	menuRepo    = "repo"         // a repo with a copy
	menuWaiting = "repo-waiting" // one that needs the user's OK
	menuNew     = "repo-new"     // one that isn't downloaded yet
	menuRepos   = "repos"        // several selected
)

func (sh *shell) contextMenus() {
	type item struct{ label, command string } // an empty label is a line
	line := item{}
	open := []item{{"Open", "open"}, {"Show in " + platform.SystemOpener.Name, "reveal"}, {"Open in Terminal", "openTerminal"}, line}
	github := []item{{"Copy GitHub URL", "copyURL"}, {"Open on GitHub", "openOnGitHub"}, line}
	update, remove := item{"Update Now", "updateSelected"}, item{"Remove", "removeSelected"}
	for name, items := range map[string][]item{
		menuRepo:    append(append(open, item{"Copy Path", "copyPath"}), append(github, update, line, remove)...),
		menuWaiting: append([]item{{"Download Full History", "allowFull"}, {"Download Current Version Only", "allowCurrent"}, line}, append(github, remove)...),
		menuNew:     append(github, update, line, remove),
		menuRepos:   {update, line, {"Copy Paths", "copyPath"}, {"Copy GitHub URLs", "copyURL"}, line, remove},
	} {
		m := application.NewContextMenu(name)
		for _, it := range items {
			if it.label == "" {
				m.AddSeparator()
				continue
			}
			m.Add(it.label).OnClick(sh.command(it.command))
		}
		m.Update()
	}
}

var pauseChoices = []struct {
	label  string
	choice vault.PauseChoice
}{{"For 1 hour", vault.PauseHour}, {"Until tomorrow", vault.PauseTomorrow}, {"Until I resume", vault.PauseResumed}}
