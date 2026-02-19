package main

import (
	"embed"
	"log"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"

	"starvault/internal/config"
	"starvault/internal/database"
	"starvault/internal/engine"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	// 1. Setup Paths
	homeDir, err := os.UserHomeDir()
	if err != nil {
		log.Fatal("Could not find user home directory")
	}
	appDataDir := filepath.Join(homeDir, ".starvault")
	// Ensure the folder exists so we can write config/db files
	os.MkdirAll(appDataDir, 0755)

	// 2. Initialize Database
	dbService, err := database.NewService(appDataDir)
	if err != nil {
		log.Fatal("Could not initialize database:", err)
	}
	defer dbService.Close()

	// 3. Initialize Config (JSON)
	cfgManager, err := config.NewManager(appDataDir)
	if err != nil {
		log.Fatal("Could not load config:", err)
	}

	// 4. Setup Engine (Use MaxWorkers from Config)
	workerPool := engine.NewPool(dbService, cfgManager.Settings.MaxWorkers)
	workerPool.Start()

	// 5. Setup App Adapter (Pass config)
	app := NewApp(dbService, workerPool, cfgManager)

	// 6. Run Wails
	err = wails.Run(&options.App{
		Title:     "StarVault",
		Width:     1200,
		Height:    800,
		MinWidth:  1024, // FIX: Enforce HD Ready width
		MinHeight: 768,  // FIX: Enforce standard vertical height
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
