package vault

import (
	"fmt"
	"log"
	"strings"
	"time"
)

// Notifications go out only for Gone from GitHub, Can't update and Paused
// by disk (spec §6). Several at once become one per kind. Repo names go in
// the body only, which the OS hides on the lock screen.

type noticeKind int

const (
	noticeGone noticeKind = iota
	noticeCantUpdate
	noticeDisk
)

type notice struct {
	kind noticeKind
	repo string // full name, for gone and can't update
	text string // the sentence, for disk
}

// notify queues a notification. It never blocks.
func (s *Service) notify(n notice) {
	select {
	case s.notices <- n:
	default:
	}
}

// notifier combines notices that arrive close together.
func (s *Service) notifier() {
	var batch []notice
	var timer <-chan time.Time
	for {
		select {
		case <-s.done:
			return
		case n := <-s.notices:
			batch = append(batch, n)
			if timer == nil {
				timer = time.After(s.cfg.NotifyDelay)
			}
		case <-timer:
			timer = nil
			s.deliver(batch)
			batch = nil
		}
	}
}

// deliver sends one notification per kind in the batch.
func (s *Service) deliver(batch []notice) {
	if !s.readSettings().notificationsOn() {
		return
	}
	for _, m := range composeNotices(batch) {
		if s.cfg.Notifier == nil {
			log.Printf("starvault: notification: %s: %s", m[0], m[1])
			continue
		}
		if err := s.cfg.Notifier.Notify(m[0], m[1]); err != nil {
			log.Printf("starvault: notification failed: %v", err)
		}
	}
}

// composeNotices turns a batch into (title, body) pairs.
func composeNotices(batch []notice) [][2]string {
	var gone, cant []string
	disk := ""
	for _, n := range batch {
		switch n.kind {
		case noticeGone:
			gone = appendUnique(gone, n.repo)
		case noticeCantUpdate:
			cant = appendUnique(cant, n.repo)
		case noticeDisk:
			disk = n.text
		}
	}
	var out [][2]string
	if len(gone) == 1 {
		out = append(out, [2]string{"A repo is gone from GitHub", gone[0] + " is gone from GitHub. Your copy is kept."})
	} else if len(gone) > 1 {
		out = append(out, [2]string{fmt.Sprintf("%d repos are gone from GitHub", len(gone)), names(gone) + " are gone from GitHub. Your copies are kept."})
	}
	if len(cant) == 1 {
		out = append(out, [2]string{"A repo can't update", cant[0] + " hasn't updated for a day. StarVault keeps trying."})
	} else if len(cant) > 1 {
		out = append(out, [2]string{fmt.Sprintf("%d repos can't update", len(cant)), names(cant) + " haven't updated for a day. StarVault keeps trying."})
	}
	if disk != "" {
		out = append(out, [2]string{"StarVault paused updates", disk})
	}
	return out
}

func appendUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

// names lists up to three names: "a, b and c", or "a, b and 4 more".
func names(list []string) string {
	switch {
	case len(list) <= 1:
		return strings.Join(list, "")
	case len(list) <= 3:
		return strings.Join(list[:len(list)-1], ", ") + " and " + list[len(list)-1]
	default:
		return strings.Join(list[:2], ", ") + fmt.Sprintf(" and %d more", len(list)-2)
	}
}
