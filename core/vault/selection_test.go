//go:build !production

package vault

import (
	"strings"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/index"
)

// Selecting everything sums up what's there and which bulk actions apply.
func TestSelection(t *testing.T) {
	w := newWorld(t, 5, map[int]int64{1: 40 << 20, 2: 2 << 20})
	s := w.service(t)
	if _, prob := s.CreateVault(ctx, w.vaultDir, "maya-dev"); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "four repos kept", 60*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusSafe] == 4 })
	ids, prob := s.ListIDs(ctx, "", index.SortName)
	if prob != nil || len(ids) != 5 {
		t.Fatalf("ids: %v %v", ids, prob)
	}
	sel, prob := s.Selection(ctx, append(ids, 99999))
	if prob != nil {
		t.Fatal(prob)
	}
	if sel.Total != 5 || sel.Kept != 4 || sel.Updatable != 4 || sel.KeptBytes <= 0 || len(sel.Missing) != 1 || sel.Missing[0] != 99999 {
		t.Errorf("selection: %+v", sel)
	}
	if len(sel.Waiting) != 1 || sel.Estimates.FullBytes <= sel.Estimates.CurrentBytes || sel.ByStatus[domain.StatusNeedsOK] != 1 {
		t.Errorf("waiting: %+v", sel)
	}
	if len(sel.Upgradable) != 1 || sel.UpgradeBytes <= 0 {
		t.Errorf("upgradable: %+v", sel)
	}

	l, prob := s.Links(ctx, ids)
	if prob != nil || len(l.URLs) != 5 || len(l.Paths) != 4 {
		t.Fatalf("links: %+v %v", l, prob)
	}
	for _, p := range l.Paths {
		if !strings.HasPrefix(p, w.vaultDir) {
			t.Errorf("path outside the vault: %s", p)
		}
	}
	if prob := s.OpenTerminal(ctx, sel.Waiting[0]); prob == nil {
		t.Error("a repo without a copy has no folder to open a terminal in")
	}
	if prob := s.OpenTerminal(ctx, sel.Upgradable[0]); prob != nil || !strings.HasPrefix(w.opener.opened[0], "terminal:") {
		t.Errorf("terminal: %v %v", prob, w.opener.opened)
	}

	// Removing them all is one action with one Undo.
	res, prob := s.Remove(ctx, ids, true)
	if prob != nil || len(res.Removed) != 5 {
		t.Fatalf("remove: %+v %v", res, prob)
	}
	if sel, _ := s.Selection(ctx, ids); sel.Total != 0 || len(sel.Missing) != 5 {
		t.Errorf("after removing: %+v", sel)
	}
	if prob := s.Restore(ctx, res.Removed); prob != nil {
		t.Fatal(prob)
	}
	if sel, _ := s.Selection(ctx, ids); sel.Total != 5 {
		t.Errorf("after Undo: %+v", sel)
	}
}
