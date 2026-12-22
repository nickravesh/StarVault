package vault

import (
	"context"
	"fmt"
	"time"

	"starvault/core/domain"
)

// Advanced are the vault's advanced settings (spec §2, Settings → Advanced).
// They're kept in vault.json, so they go with the vault.
type Advanced struct {
	Limits domain.HistoryLimits `json:"limits"`
	// DiskMargin is how many bytes of the disk stay free; 0 for the usual
	// margin (diskguard.Margin).
	DiskMargin int64 `json:"diskMargin"`
	// KeepFolders is "Update working folders: never": updates are kept, but
	// the files in the folders stay as they are.
	KeepFolders bool `json:"keepFolders"`
}

// AdvancedPatch changes some of them; nil fields stay as they are.
type AdvancedPatch struct {
	FullMaxKB   *int64 `json:"fullMaxKb,omitempty"`
	AskAboveKB  *int64 `json:"askAboveKb,omitempty"`
	AlwaysFull  *bool  `json:"alwaysFull,omitempty"`
	DiskMargin  *int64 `json:"diskMargin,omitempty"`
	KeepFolders *bool  `json:"keepFolders,omitempty"`
}

// The least and the most a margin can be: a full disk can stop the computer
// from working, and a huge margin would only look like a broken StarVault.
const (
	minDiskMargin = 1 << 30
	maxDiskMargin = domain.MarginMaxBytes
)

func (v *openVault) advanced() Advanced {
	v.mu.Lock()
	defer v.mu.Unlock()
	return Advanced{Limits: v.file.Thresholds.OrDefault(), DiskMargin: v.file.DiskMarginBytes, KeepFolders: v.file.KeepFolders}
}

func (v *openVault) historyLimits() domain.HistoryLimits { return v.advanced().Limits }

// applyAdvanced hands the settings in a vault file to the parts that use them.
func (v *openVault) applyAdvanced(vf vaultFile) {
	v.db.SetLimits(vf.Thresholds.OrDefault())
	v.disk.SetMargin(vf.DiskMarginBytes)
}

// SetAdvanced changes the vault's advanced settings. New limits also apply
// to repos that aren't downloaded yet; copies stay as they are.
func (s *Service) SetAdvanced(ctx context.Context, p AdvancedPatch) (Advanced, *domain.Problem) {
	v, prob := s.writableVault()
	if prob != nil {
		return Advanced{}, prob
	}
	bad := func(sentence, detail string) (Advanced, *domain.Problem) {
		return Advanced{}, domain.NewProblem(domain.CodeInvalidSetting, domain.ScopeInput, sentence, detail)
	}
	v.mu.Lock()
	vf := v.file
	was := vf.Thresholds.OrDefault()
	vf.Thresholds = was
	if p.FullMaxKB != nil {
		vf.Thresholds.FullMaxKB = *p.FullMaxKB
	}
	if p.AskAboveKB != nil {
		vf.Thresholds.AskAboveKB = *p.AskAboveKB
	}
	if p.AlwaysFull != nil {
		vf.Thresholds.AlwaysFull = *p.AlwaysFull
	}
	if p.DiskMargin != nil {
		vf.DiskMarginBytes = *p.DiskMargin
	}
	moveFolders := false
	if p.KeepFolders != nil {
		moveFolders = vf.KeepFolders && !*p.KeepFolders
		vf.KeepFolders = *p.KeepFolders
	}
	l := vf.Thresholds
	switch {
	case l.FullMaxKB <= 0 || l.AskAboveKB <= 0:
		v.mu.Unlock()
		return bad("Enter a size larger than 0 GB.", fmt.Sprintf("%+v", l))
	case l.FullMaxKB > l.AskAboveKB && !l.AlwaysFull:
		v.mu.Unlock()
		return bad("The size to ask above can't be smaller than the size that still gets full history.", fmt.Sprintf("%+v", l))
	case vf.DiskMarginBytes != 0 && (vf.DiskMarginBytes < minDiskMargin || vf.DiskMarginBytes > maxDiskMargin):
		v.mu.Unlock()
		return bad("StarVault can keep between "+humanBytes(minDiskMargin)+" and "+humanBytes(maxDiskMargin)+" free.", fmt.Sprint(vf.DiskMarginBytes))
	}
	if err := writeVaultFile(v.path, vf); err != nil {
		v.mu.Unlock()
		return Advanced{}, domain.Internal(err)
	}
	v.file = vf
	v.lastSlow = time.Time{} // a slow pass looks at the waiting repos again
	v.mu.Unlock()
	v.applyAdvanced(vf)

	var ids []int64
	var rev int64
	if l != was {
		var err error
		if ids, rev, err = v.db.Repolicy(ctx); err != nil {
			return Advanced{}, domain.Internal(err)
		}
	}
	if moveFolders {
		if err := v.db.MoveFoldersNow(ctx, s.cfg.Now()); err != nil {
			return Advanced{}, domain.Internal(err)
		}
	}
	if rev == 0 {
		rev, _ = v.db.Revision(ctx)
	}
	s.changed(rev, ids...)
	v.kick()
	return v.advanced(), nil
}
