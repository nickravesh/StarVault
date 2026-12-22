package main

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"

	"starvault/core/vault"
)

// eventCommand asks the window to run a menu command: "settings",
// "activity", "updateSelected" or "updateAll". The window also handles the
// same shortcuts itself where there's no native menu (Windows, Linux).
const eventCommand = "shell:command"

func init() {
	application.RegisterEvent[string](eventCommand)
}

// appMenu replaces Wails' default menu, whose View ▸ Reload would take ⌘R
// from Update now (spec §2: ⌘R updates the selection, ⇧⌘R the vault). On
// Windows the window shows no menu bar; the window handles the shortcuts.
func (sh *shell) appMenu() *application.Menu {
	command := func(name string) func(*application.Context) {
		return func(*application.Context) {
			sh.show()
			sh.app.Event.Emit(eventCommand, name)
		}
	}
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

	m.AddRole(application.EditMenu)

	repo := m.AddSubmenu("Repo")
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
	view.AddSeparator()
	view.AddRole(application.ToggleFullscreen)

	m.AddRole(application.WindowMenu)

	help := m.AddSubmenu("Help")
	help.Add("Verify Vault Now").OnClick(command("verifyVault"))
	help.Add("Rebuild Index…").OnClick(command("rebuildIndex"))
	return m
}

var pauseChoices = []struct {
	label  string
	choice vault.PauseChoice
}{{"For 1 hour", vault.PauseHour}, {"Until tomorrow", vault.PauseTomorrow}, {"Until I resume", vault.PauseResumed}}
