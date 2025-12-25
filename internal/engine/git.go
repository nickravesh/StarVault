package engine

import (
	"errors"
	"os"

	"github.com/go-git/go-git/v5"
)

// SyncRepo handles cloning or pulling a repository
func SyncRepo(url string, destination string) error {
	// 1. Check if the folder already exists
	if _, err := os.Stat(destination); os.IsNotExist(err) {
		// --- CLONE (New Repo) ---
		_, err := git.PlainClone(destination, false, &git.CloneOptions{
			URL:      url,
			Progress: os.Stdout, // Print progress to terminal for now
			Depth:    1,         // Shallow clone to save space
		})
		return err
	}

	// --- PULL (Existing Repo) ---
	// Open the existing repo
	r, err := git.PlainOpen(destination)
	if err != nil {
		return err
	}

	// Get the working directory
	w, err := r.Worktree()
	if err != nil {
		return err
	}

	// Pull changes
	err = w.Pull(&git.PullOptions{
		RemoteName: "origin",
		Depth:      1,
	})

	// "Already up-to-date" is not an error for us
	if errors.Is(err, git.NoErrAlreadyUpToDate) {
		return nil
	}

	return err
}
