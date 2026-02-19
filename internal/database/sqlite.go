package database

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "github.com/mattn/go-sqlite3" // Import the driver
)

type Service struct {
	db *sql.DB
}

// NewService initializes the database connection
func NewService(appDataPath string) (*Service, error) {
	// 1. Ensure the directory exists
	if _, err := os.Stat(appDataPath); os.IsNotExist(err) {
		os.MkdirAll(appDataPath, 0755)
	}

	// 2. Define DB path
	dbPath := filepath.Join(appDataPath, "starvault.db")
	fmt.Println("📂 Database path:", dbPath)

	// 3. Open Connection
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open db: %w", err)
	}

	// 4. Create Tables (Migration)
	service := &Service{db: db}
	if err := service.migrate(); err != nil {
		return nil, err
	}

	return service, nil
}

// migrate creates the necessary tables
func (s *Service) migrate() error {
	query := `
	CREATE TABLE IF NOT EXISTS repositories (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		github_id INTEGER,
		name TEXT UNIQUE, -- <--- FIXED: Added UNIQUE so ON CONFLICT works
		url TEXT,
		local_path TEXT,
		status TEXT DEFAULT 'pending',
		size_kb INTEGER DEFAULT 0,
		last_sync DATETIME
	);

	CREATE TABLE IF NOT EXISTS settings (
		key TEXT PRIMARY KEY,
		value TEXT
	);
	`
	_, err := s.db.Exec(query)
	if err != nil {
		return fmt.Errorf("migration failed: %w", err)
	}
	return nil
}

// Close closes the database connection
func (s *Service) Close() {
	if s.db != nil {
		s.db.Close()
	}
}

// UpdateRepoStatus updates the status and last_sync timestamp of a repo
func (s *Service) UpdateRepoStatus(id int, status string) error {
	query := `UPDATE repositories SET status = ?, last_sync = CURRENT_TIMESTAMP WHERE id = ?`
	_, err := s.db.Exec(query, status, id)
	return err
}

func (s *Service) Exec(query string, args ...interface{}) (interface{}, error) {
	return s.db.Exec(query, args...)
}

func (s *Service) Query(query string, args ...interface{}) (*sql.Rows, error) {
	return s.db.Query(query, args...)
}
