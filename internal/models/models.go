package models

import "time"

// Repo represents a single GitHub repository
type Repo struct {
	ID        int       `json:"id"`
	GithubID  int       `json:"github_id"`
	Name      string    `json:"name"`       // e.g. "wailsapp/wails"
	URL       string    `json:"url"`        // Clone URL
	LocalPath string    `json:"local_path"` // Where we saved it
	Status    string    `json:"status"`     // "pending", "synced", "error"
	SizeKB    int64     `json:"size_kb"`
	LastSync  time.Time `json:"last_sync"`
}

// Settings represents key-value user configurations
type Setting struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}
