package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// Settings represents the JSON structure
type Settings struct {
	RootPath            string `json:"root_path"`
	GithubToken         string `json:"github_token"`
	GithubUsername      string `json:"github_username"` // New: Target user
	MaxWorkers          int    `json:"max_workers"`
	AutoSync            bool   `json:"auto_sync"`
	MaxAutoDownloadSize int    `json:"max_auto_download_size"` // New: MB Limit (0 = Unlimited)
	Theme               string `json:"theme"`                  // "light" or "dark"
	HasOnboarded        bool   `json:"has_onboarded"`          // New: Wizard state
}

// Manager handles file operations
type Manager struct {
	path     string
	Settings Settings
	mu       sync.Mutex
}

// NewManager loads the config or creates default
func NewManager(appDataPath string) (*Manager, error) {
	configPath := filepath.Join(appDataPath, "config.json")

	mgr := &Manager{
		path: configPath,
		Settings: Settings{
			// Defaults
			MaxWorkers:          5,
			AutoSync:            false,
			MaxAutoDownloadSize: 1, // Default 50MB limit
			Theme:               "dark",
			HasOnboarded:        false,
		},
	}

	// Try loading if exists
	if _, err := os.Stat(configPath); err == nil {
		data, err := os.ReadFile(configPath)
		if err == nil {
			json.Unmarshal(data, &mgr.Settings)
		}
	} else {
		// Create file if not exists
		mgr.Save()
	}

	return mgr, nil
}

// Save writes current settings to disk
func (m *Manager) Save() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	data, err := json.MarshalIndent(m.Settings, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.path, data, 0644)
}
