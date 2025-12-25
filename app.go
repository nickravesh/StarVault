package main

import (
	"context"
	"database/sql" // Added for NullString handling
	"fmt"
	"os"
	"path/filepath"
	"starvault/internal/database"
	"starvault/internal/engine"
	"starvault/internal/models" // Added to use the Repo struct

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// App application struct
type App struct {
	ctx  context.Context
	db   *database.Service
	pool *engine.Pool
}

// NewApp creates a new App application struct
func NewApp(db *database.Service, pool *engine.Pool) *App {
	return &App{
		db:   db,
		pool: pool,
	}
}

// startup is called when the app starts.
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx

	// WIRE THE BRIDGE HERE:
	// Tell the pool: "When you have an event, use Wails Runtime to emit it"
	a.pool.EventEmitter = func(eventName string, data interface{}) {
		runtime.EventsEmit(a.ctx, eventName, data)
	}

	fmt.Println("✅ App bridge connected!")
}

// --- COMMANDS CALLABLE FROM FRONTEND ---

// GetRepos returns all repositories from the database for the UI
func (a *App) GetRepos() []models.Repo {
	// Query the database
	rows, err := a.db.Query("SELECT id, name, url, status, size_kb, last_sync FROM repositories ORDER BY id DESC")
	if err != nil {
		fmt.Println("Error querying repos:", err)
		return []models.Repo{}
	}
	defer rows.Close()

	var repos []models.Repo
	for rows.Next() {
		var r models.Repo
		// SQLite stores dates as strings/bytes usually.
		// We scan into a NullString to be safe and avoid crashing if it's NULL or invalid.
		var lastSync sql.NullString

		err := rows.Scan(&r.ID, &r.Name, &r.URL, &r.Status, &r.SizeKB, &lastSync)
		if err != nil {
			fmt.Println("Error scanning row:", err)
			continue
		}

		repos = append(repos, r)
	}
	return repos
}

// AddTestRepos inserts dummy data into SQLite so we have something to sync
func (a *App) AddTestRepos() string {
	repos := []struct {
		Name string
		URL  string
	}{
		{"charmbracelet/bubbletea", "https://github.com/charmbracelet/bubbletea.git"},
		{"anthropic/sdk-go", "https://github.com/anthropics/anthropic-sdk-go.git"},
		{"spf13/cobra", "https://github.com/spf13/cobra.git"},
	}

	// 1. Get User Home Directory correctly
	home, err := os.UserHomeDir()
	if err != nil {
		return "Error finding home directory"
	}

	// 2. Construct the storage path
	basePath := filepath.Join(home, ".starvault", "repos")

	for _, r := range repos {
		// 3. Insert into DB with the full calculated path
		localPath := filepath.Join(basePath, r.Name)

		_, err := a.db.Exec("INSERT INTO repositories (name, url, local_path) VALUES (?, ?, ?)",
			r.Name, r.URL, localPath)

		if err != nil {
			fmt.Println("Skipping duplicate or error:", r.Name)
		}
	}
	return "Test repos added to Database"
}

// StartSync triggers the worker pool
func (a *App) StartSync() string {
	// 1. Fetch pending repos from DB
	// We now fetch 'local_path' as well so the worker knows where to put it
	rows, err := a.db.Query("SELECT id, name, url, local_path FROM repositories")
	if err != nil {
		return "Error fetching repos: " + err.Error()
	}
	defer rows.Close()

	count := 0

	for rows.Next() {
		var id int
		var name, url, localPath string

		// Scan the path from the DB
		err = rows.Scan(&id, &name, &url, &localPath)
		if err != nil {
			continue
		}

		// 3. Add to Pool
		a.pool.AddJob(engine.Job{
			RepoID:    id,
			Name:      name,
			Url:       url,
			LocalPath: localPath,
		})
		count++
	}

	return fmt.Sprintf("Started syncing %d repositories...", count)
}

// Helper to access DB directly if needed
func (a *App) DB() *database.Service {
	return a.db
}
