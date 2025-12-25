package main

import (
	"embed"
	"log"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"

	"starvault/internal/database"
	"starvault/internal/engine"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	// 1. Setup DB
	homeDir, err := os.UserHomeDir()
	if err != nil {
		log.Fatal("Could not find user home directory")
	}
	appDataDir := filepath.Join(homeDir, ".starvault")

	dbService, err := database.NewService(appDataDir)
	if err != nil {
		log.Fatal("Could not initialize database:", err)
	}
	defer dbService.Close()

	// 2. Setup Engine
	workerPool := engine.NewPool(dbService, 5) // 5 Workers
	workerPool.Start()

	// 3. Setup App Adapter
	app := NewApp(dbService, workerPool)

	// 4. Run Wails
	err = wails.Run(&options.App{
		Title:  "StarVault",
		Width:  1024,
		Height: 768,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 27, G: 38, B: 54, A: 1},
		OnStartup:        app.startup,
		Bind: []interface{}{
			app,
		},
	})

	if err != nil {
		println("Error:", err.Error())
	}
}
