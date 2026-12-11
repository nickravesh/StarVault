package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"starvault/internal/config"
	"starvault/internal/database"
	"starvault/internal/engine"
	"starvault/internal/models"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// App application struct
type App struct {
	ctx    context.Context
	db     *database.Service
	pool   *engine.Pool
	config *config.Manager
}

// VaultStats represents the archive completeness
type VaultStats struct {
	TotalSizeKB  int64 `json:"total_size_kb"`
	SyncedSizeKB int64 `json:"synced_size_kb"`
	Percentage   int   `json:"percentage"`
}

// NewApp creates a new App application struct
func NewApp(db *database.Service, pool *engine.Pool, cfg *config.Manager) *App {
	return &App{
		db:     db,
		pool:   pool,
		config: cfg,
	}
}

// startup is called when the app starts.
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.pool.EventEmitter = func(eventName string, data interface{}) {
		runtime.EventsEmit(a.ctx, eventName, data)
	}

	// --- AUTO-SYNC LOGIC ---
	if a.config.Settings.AutoSync && a.config.Settings.RootPath != "" {
		fmt.Println("🚀 Auto-Sync Enabled: Starting background sync...")
		go a.StartSync()
	}

	fmt.Println("✅ App bridge connected!")
}

// --- CONFIGURATION METHODS ---

func (a *App) GetSettings() config.Settings {
	return a.config.Settings
}

func (a *App) UpdateSettings(s config.Settings) string {
	a.config.Settings = s
	err := a.config.Save()
	if err != nil {
		return "Error saving settings: " + err.Error()
	}
	// Update pool size dynamically
	a.pool.MaxWorkers = s.MaxWorkers
	return "Settings Saved"
}

// CompleteOnboarding saves settings and triggers the first metadata fetch
func (a *App) CompleteOnboarding(s config.Settings) string {
	s.HasOnboarded = true
	a.config.Settings = s
	if err := a.config.Save(); err != nil {
		return "Error saving config: " + err.Error()
	}

	// Trigger the first fetch of starred repos
	go a.SyncMetadata()

	return "Onboarding Complete"
}

func (a *App) SelectDirectory() string {
	selection, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Select Repository Storage Folder",
	})
	if err != nil || selection == "" {
		return ""
	}
	return selection
}

// GetVaultStats calculates the total size of repos vs synced repos
func (a *App) GetVaultStats() VaultStats {
	var stats VaultStats

	// 1. Get Total Size (Potential)
	rows, err := a.db.Query("SELECT COALESCE(SUM(size_kb), 0) FROM repositories")
	if err == nil {
		defer rows.Close()
		if rows.Next() {
			rows.Scan(&stats.TotalSizeKB)
		}
	}

	// 2. Get Synced Size (Actual on Disk)
	rows2, err := a.db.Query("SELECT COALESCE(SUM(size_kb), 0) FROM repositories WHERE status = 'synced'")
	if err == nil {
		defer rows2.Close()
		if rows2.Next() {
			rows2.Scan(&stats.SyncedSizeKB)
		}
	}

	// 3. Calculate Percentage
	if stats.TotalSizeKB > 0 {
		stats.Percentage = int((float64(stats.SyncedSizeKB) / float64(stats.TotalSizeKB)) * 100)
	}

	return stats
}

// --- GITHUB API INTEGRATION ---

type GithubRepo struct {
	ID       int    `json:"id"`
	FullName string `json:"full_name"` // e.g. "owner/repo"
	CloneURL string `json:"clone_url"`
	Size     int    `json:"size"` // Size in KB
}

// SyncMetadata fetches the list of starred repos from GitHub and saves to DB
func (a *App) SyncMetadata() {
	fmt.Println("🔥 SyncMetadata: Starting...")

	username := strings.TrimSpace(a.config.Settings.GithubUsername)
	token := strings.TrimSpace(a.config.Settings.GithubToken)
	sizeLimitKB := a.config.Settings.MaxAutoDownloadSize * 1024

	fmt.Printf("🔥 SyncMetadata: Username='%s' (Token Length=%d) Limit=%dKB\n", username, len(token), sizeLimitKB)

	if username == "" {
		fmt.Println("🔥 SyncMetadata: Error - No username")
		runtime.EventsEmit(a.ctx, "sync:error", map[string]string{"name": "System", "msg": "No username configured"})
		return
	}

	runtime.EventsEmit(a.ctx, "sync:start", map[string]string{"name": "Fetching GitHub Stars..."})

	page := 1
	client := &http.Client{}
	totalAdded := 0
	skippedCount := 0

	for {
		// GitHub API: Get Starred Repos (100 per page)
		url := fmt.Sprintf("https://api.github.com/users/%s/starred?per_page=100&page=%d", username, page)
		fmt.Printf("🔥 SyncMetadata: Requesting %s\n", url)

		req, _ := http.NewRequest("GET", url, nil)

		// CRITICAL: Mimic Browser
		req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
		req.Header.Set("Accept", "application/vnd.github.v3+json")

		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}

		resp, err := client.Do(req)
		if err != nil {
			fmt.Printf("🔥 SyncMetadata: Network Error - %v\n", err)
			runtime.EventsEmit(a.ctx, "sync:error", map[string]string{"name": "GitHub API", "msg": err.Error()})
			return
		}

		fmt.Printf("🔥 SyncMetadata: Response Code %d\n", resp.StatusCode)

		if resp.StatusCode != 200 {
			resp.Body.Close()
			runtime.EventsEmit(a.ctx, "sync:error", map[string]string{"name": "GitHub API", "msg": fmt.Sprintf("Status %d: Check username/token", resp.StatusCode)})
			return
		}

		var stars []GithubRepo
		if err := json.NewDecoder(resp.Body).Decode(&stars); err != nil {
			fmt.Printf("🔥 SyncMetadata: JSON Decode Error - %v\n", err)
			resp.Body.Close()
			break
		}
		resp.Body.Close()

		fmt.Printf("🔥 SyncMetadata: Page %d found %d stars\n", page, len(stars))

		if len(stars) == 0 {
			break // No more pages
		}

		// Insert into DB
		basePath := a.config.Settings.RootPath
		for _, repo := range stars {
			localPath := filepath.Join(basePath, repo.FullName)

			// Determine Status based on Size
			status := "pending"
			// If limit > 0 and repo size exceeds it -> 'skipped'
			if sizeLimitKB > 0 && repo.Size > sizeLimitKB {
				status = "skipped"
				skippedCount++
			}

			// The 'ON CONFLICT(name)' requires 'name' to be UNIQUE in SQLite schema
			// Logic: If status was 'pending' (waiting for download), we allow updating it to 'skipped' or vice versa based on new size settings.
			// But if status is already 'synced', we leave it alone.
			_, err := a.db.Exec(`
				INSERT INTO repositories (github_id, name, url, local_path, size_kb, status) 
				VALUES (?, ?, ?, ?, ?, ?)
				ON CONFLICT(name) DO UPDATE SET 
					size_kb = excluded.size_kb,
					status = CASE WHEN status = 'pending' OR status = 'skipped' THEN excluded.status ELSE status END
			`, repo.ID, repo.FullName, repo.CloneURL, localPath, repo.Size, status)

			if err == nil {
				totalAdded++
			} else {
				// Log DB errors if they happen
				fmt.Printf("🔥 DB Error inserting %s: %v\n", repo.FullName, err)
			}
		}

		if page > 100 {
			break
		}
		page++
	}

	fmt.Printf("🔥 SyncMetadata: Finished. Total Added: %d (Skipped: %d)\n", totalAdded, skippedCount)
	runtime.EventsEmit(a.ctx, "metadata:complete", map[string]string{"msg": fmt.Sprintf("Found %d repositories (%d skipped)", totalAdded, skippedCount)})
}

// DownloadRepositories manually triggers download for a list of IDs (Used by Gatekeeper)
func (a *App) DownloadRepositories(ids []int) string {
	if len(ids) == 0 {
		return "No repositories selected"
	}

	// 1. Update status to 'pending' in DB
	for _, id := range ids {
		a.db.Exec("UPDATE repositories SET status = 'pending' WHERE id = ?", id)
	}

	// 2. Trigger the Sync
	return a.StartSync()
}

// --- REPOSITORY COMMANDS ---

func (a *App) GetRepos() []models.Repo {
	rows, err := a.db.Query("SELECT id, name, url, status, size_kb, last_sync FROM repositories ORDER BY id DESC")
	if err != nil {
		fmt.Println("Error querying repos:", err)
		return []models.Repo{}
	}
	defer rows.Close()

	var repos []models.Repo
	for rows.Next() {
		var r models.Repo
		var lastSync sql.NullString
		err := rows.Scan(&r.ID, &r.Name, &r.URL, &r.Status, &r.SizeKB, &lastSync)
		if err != nil {
			continue
		}
		repos = append(repos, r)
	}
	return repos
}

func (a *App) AddTestRepos() string {
	// Keep existing logic for testing
	repos := []struct {
		Name string
		URL  string
	}{
		{"charmbracelet/bubbletea", "https://github.com/charmbracelet/bubbletea.git"},
		{"anthropic/sdk-go", "https://github.com/anthropics/anthropic-sdk-go.git"},
		{"spf13/cobra", "https://github.com/spf13/cobra.git"},
	}

	basePath := a.config.Settings.RootPath
	if basePath == "" {
		home, _ := os.UserHomeDir()
		basePath = filepath.Join(home, ".starvault", "repos")
	}

	for _, r := range repos {
		localPath := filepath.Join(basePath, r.Name)
		a.db.Exec("INSERT INTO repositories (name, url, local_path) VALUES (?, ?, ?)", r.Name, r.URL, localPath)
	}
	return "Test repos added"
}

func (a *App) StartSync() string {
	if a.config.Settings.RootPath == "" {
		return "Error: No storage directory selected in Settings."
	}

	// Only fetch 'pending' repos. Skipped/Synced/Error are ignored unless manually reset.
	rows, err := a.db.Query("SELECT id, name, url, local_path FROM repositories WHERE status = 'pending'")
	if err != nil {
		return "Error fetching repos: " + err.Error()
	}
	defer rows.Close()

	count := 0
	for rows.Next() {
		var id int
		var name, url, localPath string
		rows.Scan(&id, &name, &url, &localPath)
		a.pool.AddJob(engine.Job{RepoID: id, Name: name, Url: url, LocalPath: localPath})
		count++
	}
	return fmt.Sprintf("Started syncing %d repositories...", count)
}

func (a *App) DB() *database.Service {
	return a.db
}
