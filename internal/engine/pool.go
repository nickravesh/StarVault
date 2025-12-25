package engine

import (
	"fmt"
	"starvault/internal/database"
	"sync"
)

// Job represents a unit of work
type Job struct {
	RepoID    int
	Name      string
	Url       string
	LocalPath string
}

// Pool orchestrates the workers
type Pool struct {
	db         *database.Service
	JobQueue   chan Job
	Wait       *sync.WaitGroup
	MaxWorkers int
	// NEW: A function callback to send events to the UI
	EventEmitter func(eventName string, data interface{})
}

// NewPool initializes the worker pool
func NewPool(db *database.Service, maxWorkers int) *Pool {
	return &Pool{
		db:         db,
		JobQueue:   make(chan Job, 1000),
		Wait:       &sync.WaitGroup{},
		MaxWorkers: maxWorkers,
		// Default to empty function to prevent nil pointer panic if not set
		EventEmitter: func(e string, d interface{}) {},
	}
}

// Start launches the background workers
func (p *Pool) Start() {
	for i := 0; i < p.MaxWorkers; i++ {
		p.Wait.Add(1)
		go p.worker(i)
	}
	fmt.Printf("🚀 Engine started with %d workers\n", p.MaxWorkers)
}

// worker is the actual background process
func (p *Pool) worker(id int) {
	defer p.Wait.Done()

	for job := range p.JobQueue {
		// Emit Event: Started
		p.EventEmitter("sync:start", map[string]interface{}{"name": job.Name})

		p.db.UpdateRepoStatus(job.RepoID, "syncing")

		err := SyncRepo(job.Url, job.LocalPath)

		if err != nil {
			fmt.Printf("❌ Error syncing %s: %v\n", job.Name, err)
			p.db.UpdateRepoStatus(job.RepoID, "error")
			// Emit Event: Error
			p.EventEmitter("sync:error", map[string]interface{}{"name": job.Name, "msg": err.Error()})
		} else {
			fmt.Printf("✅ Synced: %s\n", job.Name)
			p.db.UpdateRepoStatus(job.RepoID, "synced")
			// Emit Event: Success
			p.EventEmitter("sync:success", map[string]interface{}{"name": job.Name})
		}
	}
}

func (p *Pool) AddJob(j Job) {
	p.JobQueue <- j
}
