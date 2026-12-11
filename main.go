// Command starvault is the StarVault desktop app: a thin Wails v3 shell over
// the UI-independent core in ./core.
package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	vs := &VaultService{}
	var win *application.WebviewWindow
	app := application.New(application.Options{
		Name:        "StarVault",
		Description: "Keeps a safe local copy of the GitHub repos you star",
		Services:    []application.Service{application.NewService(vs)},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		// Closing the window quits in phase 1; the tray arrives in phase 2.
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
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
	startSelfTest(app, win, vs)

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
