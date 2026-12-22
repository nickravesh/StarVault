// Package localapi is how the command line asks the running app to do
// something (system design §3.4): a few HTTP requests over a Unix socket in
// StarVault's own data folder, which only the user can open. It never
// listens on the network. Windows 10 and later have Unix sockets too.
package localapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"starvault/core/domain"
	"starvault/core/vault"
)

const (
	socketName = "app.sock"
	// pointerName holds the socket's path when the data folder's own path
	// is too long for one.
	pointerName = "app.sock.path"
	// maxSocketPath is the longest path a socket can have everywhere: macOS
	// allows 104 bytes with the closing zero.
	maxSocketPath = 103
	maxRequest    = 1 << 20
)

// ErrNotRunning means StarVault isn't running on this computer.
var ErrNotRunning = errors.New("StarVault isn't running")

// Status is what only the running app knows.
type Status struct {
	Version     string          `json:"version"`
	Vault       string          `json:"vault"` // "" when none is open
	Offline     bool            `json:"offline"`
	PausedUntil time.Time       `json:"pausedUntil,omitzero"`
	Running     int             `json:"running"` // repos being downloaded or updated
	Problem     *domain.Problem `json:"problem,omitempty"`
}

// AddRequest adds the repos named in Text. History is "" for the usual
// choice by size.
type AddRequest struct {
	Text    string         `json:"text"`
	History domain.History `json:"history"`
}

// AddReply says what became of each repo.
type AddReply struct {
	Added    []string   `json:"added"`
	Restored []string   `json:"restored"`
	InVault  []string   `json:"inVault"`
	Problems []NotAdded `json:"problems"`
}

// NotAdded is a repo that couldn't be added, and why.
type NotAdded struct {
	Input   string          `json:"input"`
	Problem *domain.Problem `json:"problem"`
}

// UpdateRequest checks the repos named now, or everything without names.
type UpdateRequest struct {
	Repos []string `json:"repos"`
}

// UpdateReply names the repos being checked; none means all of them.
type UpdateReply struct {
	Repos []string `json:"repos"`
}

// reply wraps every answer: a result or a problem.
type reply struct {
	Result  json.RawMessage `json:"result,omitempty"`
	Problem *domain.Problem `json:"problem,omitempty"`
}

// App is what the running app does for the command line; vault.Service is
// one.
type App interface {
	Summary(context.Context) (vault.Summary, *domain.Problem)
	HasVault() bool
	AddNamed(ctx context.Context, text string, history domain.History) (vault.NamedResult, *domain.Problem)
	UpdateNamed(ctx context.Context, repos []string) ([]string, *domain.Problem)
}

// Server answers the command line until it's closed.
type Server struct {
	http   *http.Server
	cancel context.CancelFunc
	remove []string
}

// Serve starts answering in the data folder. It fails if another StarVault
// already does.
func Serve(dataDir string, app App, log *slog.Logger) (*Server, error) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if c, err := Dial(dataDir); err == nil {
		c.Close()
		return nil, errors.New("another StarVault is answering already")
	}
	path := filepath.Join(dataDir, socketName)
	pointer := filepath.Join(dataDir, pointerName)
	s := &Server{}
	_ = os.Remove(pointer)
	if len(path) > maxSocketPath {
		// A folder of its own that only the user can open, like the data
		// folder; the pointer to it is in the data folder.
		dir, err := os.MkdirTemp("", "starvault")
		if err != nil {
			return nil, err
		}
		path = filepath.Join(dir, socketName)
		s.remove = []string{path, dir, pointer}
		if err := os.WriteFile(pointer, []byte(path), 0o600); err != nil {
			s.cleanUp()
			return nil, err
		}
	} else {
		_ = os.Remove(path) // left by a crash
		s.remove = []string{path}
	}
	l, err := net.Listen("unix", path)
	if err == nil {
		err = os.Chmod(path, 0o600)
	}
	if err != nil {
		if l != nil {
			l.Close()
		}
		s.cleanUp()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.http = &http.Server{
		Handler: handler(app), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
		ErrorLog:    slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	go s.http.Serve(l)
	return s, nil
}

// Close stops answering. A request being answered is given up.
func (s *Server) Close() error {
	s.cancel()
	err := s.http.Close()
	s.cleanUp()
	return err
}

func (s *Server) cleanUp() {
	for _, p := range s.remove {
		_ = os.Remove(p)
	}
}

func handler(app App) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		st := Status{Version: domain.Version}
		if app.HasVault() {
			sum, prob := app.Summary(r.Context())
			if prob != nil {
				answer(w, nil, prob)
				return
			}
			st.Vault, st.Offline, st.PausedUntil, st.Problem = sum.Vault.Path, sum.Offline, sum.PausedUntil, sum.Problem
			st.Running = len(sum.Active)
		}
		answer(w, st, nil)
	})
	mux.HandleFunc("POST /v1/add", func(w http.ResponseWriter, r *http.Request) {
		var req AddRequest
		if !read(w, r, &req) {
			return
		}
		res, prob := app.AddNamed(r.Context(), req.Text, req.History)
		if prob != nil {
			answer(w, nil, prob)
			return
		}
		out := AddReply{Added: res.Added, Restored: res.Restored, InVault: res.InVault, Problems: []NotAdded{}}
		for _, c := range res.Problems {
			out.Problems = append(out.Problems, NotAdded{Input: c.Input, Problem: c.Problem})
		}
		answer(w, out, nil)
	})
	mux.HandleFunc("POST /v1/update", func(w http.ResponseWriter, r *http.Request) {
		var req UpdateRequest
		if !read(w, r, &req) {
			return
		}
		names, prob := app.UpdateNamed(r.Context(), req.Repos)
		answer(w, UpdateReply{Repos: names}, prob)
	})
	return mux
}

func read(w http.ResponseWriter, r *http.Request, into any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequest)).Decode(into); err != nil {
		answer(w, nil, domain.NewProblem(domain.CodeInternal, domain.ScopeInput, "StarVault didn't understand that request.", err.Error()))
		return false
	}
	return true
}

func answer(w http.ResponseWriter, result any, prob *domain.Problem) {
	out := reply{Problem: prob}
	if prob == nil {
		out.Result, _ = json.Marshal(result)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// Client asks the running app.
type Client struct{ http *http.Client }

// Dial finds the running app, or returns ErrNotRunning.
func Dial(dataDir string) (*Client, error) {
	path := filepath.Join(dataDir, socketName)
	if b, err := os.ReadFile(filepath.Join(dataDir, pointerName)); err == nil {
		path = strings.TrimSpace(string(b))
	}
	if len(path) > maxSocketPath {
		return nil, ErrNotRunning
	}
	dial := func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", path)
	}
	// A socket left by a crash is there, and nothing answers.
	c, err := dial(context.Background())
	if err != nil {
		return nil, ErrNotRunning
	}
	c.Close()
	return &Client{http: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
	}}}, nil
}

// Close ends the connection.
func (c *Client) Close() { c.http.CloseIdleConnections() }

// Status asks how the app is doing.
func (c *Client) Status(ctx context.Context) (Status, *domain.Problem) {
	var st Status
	prob := c.call(ctx, http.MethodGet, "status", nil, &st)
	return st, prob
}

// Add asks the app to keep more repos.
func (c *Client) Add(ctx context.Context, req AddRequest) (AddReply, *domain.Problem) {
	var out AddReply
	prob := c.call(ctx, http.MethodPost, "add", req, &out)
	return out, prob
}

// Update asks the app to check repos now.
func (c *Client) Update(ctx context.Context, req UpdateRequest) (UpdateReply, *domain.Problem) {
	var out UpdateReply
	prob := c.call(ctx, http.MethodPost, "update", req, &out)
	return out, prob
}

func (c *Client) call(ctx context.Context, method, name string, body, into any) *domain.Problem {
	broken := func(detail string) *domain.Problem {
		return domain.NewProblem(domain.CodeInternal, domain.ScopeVault, "StarVault didn't answer as expected. It may be another version than this command.", detail)
	}
	b, err := json.Marshal(body)
	if err != nil {
		return broken(err.Error())
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://starvault/v1/"+name, bytes.NewReader(b))
	if err != nil {
		return broken(err.Error())
	}
	res, err := c.http.Do(req)
	if err != nil {
		return broken(err.Error())
	}
	defer res.Body.Close()
	b, err = io.ReadAll(res.Body)
	if err != nil {
		return broken(err.Error())
	}
	var out reply
	if err := json.Unmarshal(b, &out); err != nil || res.StatusCode != http.StatusOK {
		return broken(res.Status)
	}
	if out.Problem != nil {
		return out.Problem
	}
	if err := json.Unmarshal(out.Result, into); err != nil {
		return broken(err.Error())
	}
	return nil
}
