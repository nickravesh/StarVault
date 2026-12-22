package vault

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"starvault/core/applog"
	"starvault/core/domain"
	"starvault/core/platform"
)

// How much of the log a report has. It's made to be pasted into an issue,
// and GitHub takes 65,536 characters in one.
const (
	diagLogLines = 200
	diagLogBytes = 40_000
)

// Diagnostics returns a report of StarVault's state for someone looking into
// a problem (spec §2, Help → Copy Diagnostics…). Nothing is sent anywhere:
// the window shows it first, and the user copies it. The home and vault
// folders are always hidden, and repos and profiles unless names is set.
//
// It works without an open vault too, because that's when it's needed most.
func (s *Service) Diagnostics(ctx context.Context, names bool) string {
	var b strings.Builder
	line := func(k, format string, args ...any) {
		fmt.Fprintf(&b, "%-11s "+format+"\n", append([]any{k + ":"}, args...)...)
	}
	version := s.cfg.Version
	if version == "" {
		version = "development"
	}
	line("StarVault", "%s", version)
	line("System", "%s, %s", platform.OSVersion(), runtime.GOARCH)

	st := s.readSettings()
	home, _ := os.UserHomeDir()
	scrub := applog.Scrubber{Home: home, Vault: st.LastVault, HideNames: !names}
	v, prob := s.vault()
	if prob != nil {
		// The file that's written for each git isn't this vault's yet.
		if g, err := s.cfg.NewGit(s.cfg.DataDir); err != nil {
			line("Git", "%v", err)
		} else {
			line("Git", "%s at %s", g.Version(), g.Path())
		}
		line("Vault", "not open")
		if st.LastVault != "" {
			_, err := os.Stat(filepath.Join(st.LastVault, ".starvault", "vault.json"))
			line("Last vault", "%s, there: %t", st.LastVault, err == nil)
		}
	} else {
		scrub.Vault = v.path
		s.diagnoseVault(ctx, v, line, &scrub)
	}
	line("Background", "%s, start at login %t, notifications %t", keepRunning(st.KeepRunning), st.StartAtLogin, st.notificationsOn())
	line("Opens with", "%s, terminal %s", orFirst(st.Opener), orFirst(st.Terminal))
	tok := s.Token()
	kind := ""
	if tok.Status != TokenNone {
		kind = ", classic"
		if tok.Info.FineGrained {
			kind = ", fine-grained"
		}
	}
	line("Token", "%s%s", tok.Status, kind)

	if s.cfg.LogTail != nil {
		lines := s.cfg.LogTail(diagLogLines)
		size := 0
		from := len(lines)
		for from > 0 && size+len(lines[from-1]) < diagLogBytes {
			from--
			size += len(lines[from]) + 1
		}
		fmt.Fprintf(&b, "\nLog, last %d lines:\n%s\n", len(lines)-from, strings.Join(lines[from:], "\n"))
	}
	return scrub.Clean(b.String())
}

func (s *Service) diagnoseVault(ctx context.Context, v *openVault, line func(k, format string, args ...any), scrub *applog.Scrubber) {
	now := s.cfg.Now()
	line("Git", "%s at %s", v.git.Version(), v.git.Path())
	v.mu.Lock()
	mode, format, prob, paused := v.mode, v.file.Format, v.problem, v.pausedUntil
	active := map[string]int{}
	for _, j := range v.active {
		active[j.kind]++
	}
	v.mu.Unlock()
	if mode == "" {
		mode = "open"
	}
	line("Vault", "%s, format %d, at %s", mode, format, v.path)
	if prob != nil {
		line("Problem", "%s: %s", prob.Code, prob.Detail)
	}
	d, err := v.db.Diagnostics(ctx)
	if err != nil {
		line("Index", "%v", err)
		return
	}
	scrub.Names, scrub.Logins = d.Names, d.Logins
	line("Index", "schema %d, %s; README words %s", d.Schema, fileSize(s.indexFor(v.id)), fileSize(filepath.Join(filepath.Dir(s.indexFor(v.id)), "readme.db")))
	if srcs, err := v.db.Sources(ctx); err == nil {
		for _, src := range srcs {
			if src.Kind == domain.SourceStars {
				line("Profile", "%s: %d pages, checked %s", src.Login, src.Pages, ago(src.LastCheckedAt, now))
			}
		}
	}
	if c, err := v.db.Counts(ctx, now); err == nil {
		byStatus := map[string]int{}
		for k, n := range c.ByStatus {
			byStatus[string(k)] = n
		}
		line("Repos", "%d: %s", c.Total, tally(byStatus))
	}
	line("Copies", "%s; folders: %s", tally(d.History), tally(d.Folders))
	line("Waiting", "%s", tally(d.Holds))
	line("Problems", "%s", tally(d.Problems))
	line("Also", "%d removed, %d preserved versions, %d of them open", d.Removed, d.Preserved, d.Opened)
	line("Running", "%s", tally(active))
	if now.Before(paused) {
		line("Paused", "until %s", paused.UTC().Format(time.RFC3339))
	}
	a := v.advanced()
	if sp, margin, reserved, err := v.disk.Status(); err != nil {
		line("Disk", "%v", err)
	} else {
		line("Disk", "%s free of %s, keeps %s free, %s reserved", humanBytes(sp.Free), humanBytes(sp.Total), humanBytes(margin), humanBytes(reserved))
	}
	line("Limits", "full history to %d KB, asks above %d KB, always full %t, space limit %d, updates folders %t",
		a.Limits.FullMaxKB, a.Limits.AskAboveKB, a.Limits.AlwaysFull, v.spaceLimit(), !a.KeepFolders)
}

func keepRunning(b *bool) string {
	switch {
	case b == nil:
		return "not asked yet"
	case *b:
		return "on"
	default:
		return "off"
	}
}

func orFirst(id string) string {
	if id == "" {
		return "the first found"
	}
	return id
}

// tally writes counts as "Safe 60, Updating 1", without zeros.
func tally(m map[string]int) string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if m[k] > 0 {
			out = append(out, fmt.Sprintf("%s %d", k, m[k]))
		}
	}
	if len(out) == 0 {
		return "none"
	}
	return strings.Join(out, ", ")
}

// fileSize is a database's size, with what it has yet to write into it.
func fileSize(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return "none"
	}
	n := st.Size()
	if wal, err := os.Stat(path + "-wal"); err == nil {
		n += wal.Size()
	}
	return humanBytes(n)
}

func ago(t, now time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return now.Sub(t).Round(time.Second).String() + " ago"
}
