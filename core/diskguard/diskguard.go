// Package diskguard keeps the vault from filling the disk (system design
// §3.7): it keeps a margin free and reserves space before each download.
package diskguard

import (
	"fmt"
	"sync"

	"starvault/core/domain"
)

// Space is a volume's capacity.
type Space struct {
	Free  int64 `json:"free"`  // available to this user
	Total int64 `json:"total"` // volume size
}

// Margin is the free space StarVault always leaves: max(10 GB, 5% of the
// volume), capped at 50 GB.
func Margin(total int64) int64 {
	m := int64(float64(total) * domain.MarginFraction)
	if m < domain.MarginMinBytes {
		m = domain.MarginMinBytes
	}
	if m > domain.MarginMaxBytes {
		m = domain.MarginMaxBytes
	}
	return m
}

// Guard tracks reservations against one volume.
type Guard struct {
	path     string
	stat     func(string) (Space, error)
	mu       sync.Mutex
	reserved int64
	margin   int64 // the user's own margin; 0 means the usual one
	usual    int64 // replaces Margin(total) in development builds
}

// New returns a guard for the volume holding path.
func New(path string) *Guard { return &Guard{path: path, stat: Stat} }

// NewWithStat is New with a custom space reader, for tests.
func NewWithStat(path string, stat func(string) (Space, error)) *Guard {
	return &Guard{path: path, stat: stat}
}

// WithMargin fixes the margin instead of deriving it from the disk size.
// Development builds use it to run on nearly full disks.
func (g *Guard) WithMargin(bytes int64) *Guard {
	g.usual = bytes
	return g
}

// SetMargin keeps bytes free from now on, or the usual margin for 0
// (Settings → Advanced).
func (g *Guard) SetMargin(bytes int64) {
	g.mu.Lock()
	g.margin = bytes
	g.mu.Unlock()
}

// marginFor needs g.mu.
func (g *Guard) marginFor(total int64) int64 {
	if g.margin > 0 {
		return g.margin
	}
	if g.usual > 0 {
		return g.usual
	}
	return Margin(total)
}

// ErrNoRoom means an operation would cut into the margin.
type ErrNoRoom struct {
	Need, Free, Margin int64
}

func (e *ErrNoRoom) Error() string {
	return fmt.Sprintf("needs %d bytes, %d free, keeping %d free", e.Need, e.Free, e.Margin)
}

// Reservation holds space for one operation until released.
type Reservation struct {
	g     *Guard
	bytes int64
	once  sync.Once
}

// Bytes is how much the reservation holds.
func (r *Reservation) Bytes() int64 { return r.bytes }

// Release returns the reserved space.
func (r *Reservation) Release() {
	r.once.Do(func() {
		r.g.mu.Lock()
		r.g.reserved -= r.bytes
		r.g.mu.Unlock()
	})
}

// Reserve holds bytes for an operation if they fit above the margin,
// counting other operations' reservations.
func (g *Guard) Reserve(bytes int64) (*Reservation, error) {
	sp, err := g.stat(g.path)
	if err != nil {
		return nil, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	m := g.marginFor(sp.Total)
	if sp.Free-g.reserved-bytes < m {
		return nil, &ErrNoRoom{Need: bytes, Free: sp.Free - g.reserved, Margin: m}
	}
	g.reserved += bytes
	return &Reservation{g: g, bytes: bytes}, nil
}

// Fits reports whether extra bytes still fit above the margin right now,
// for checks during an operation (for example before checkout). The
// caller's own reservation is excluded with own.
func (g *Guard) Fits(extra int64, own *Reservation) error {
	sp, err := g.stat(g.path)
	if err != nil {
		return err
	}
	g.mu.Lock()
	others := g.reserved
	if own != nil {
		others -= own.bytes
	}
	m := g.marginFor(sp.Total)
	g.mu.Unlock()
	if sp.Free-others-extra < m {
		return &ErrNoRoom{Need: extra, Free: sp.Free - others, Margin: m}
	}
	return nil
}

// Status reports the volume's space, the margin and what's reserved.
func (g *Guard) Status() (Space, int64, int64, error) {
	sp, err := g.stat(g.path)
	if err != nil {
		return sp, 0, 0, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return sp, g.marginFor(sp.Total), g.reserved, nil
}
