// Command starvault is the StarVault desktop app: a thin Wails v3 shell over
// the UI-independent core in ./core.
package main

import (
	"embed"
	"log"
	"log/slog"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	vs := newVaultService()
	var win *application.WebviewWindow
	app := application.New(application.Options{
		Name:        "StarVault",
		Description: "Keeps a safe local copy of the GitHub repos you star",
		Services:    []application.Service{application.NewService(vs)},
		// Wails writes the arguments of every call from the window at the
		// debug level. One of them is the GitHub token, so never go there.
		LogLevel: slog.LevelInfo,
		Assets: application.AssetOptions{
			Handler: vs.readmes.Handler(application.AssetFileServerFS(assets)),
		},
		// Closing the window hides it: StarVault keeps working from the
		// tray (shell.go), and quits only from the tray or as the user chose.
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		Windows: application.WindowsOptions{DisableQuitOnLastWindowClosed: true},
		Linux:   application.LinuxOptions{DisableQuitOnLastWindowClosed: true},
		// A second launch shows the running window instead of a second app
		// working on the same vault.
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.starvault.app",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if win != nil {
					win.Show()
					win.Focus()
				}
			},
		},
	})
	vs.app = app

	win = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "StarVault",
		Width:     1100,
		Height:    720,
		MinWidth:  760,
		MinHeight: 480,
		URL:       "/",
	})
	newShell(app, win, vs, newAutostart(app))
	startSelfTest(app, win, vs)

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
