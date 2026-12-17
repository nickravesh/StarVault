package main

import (
	"bytes"
	"image/png"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/index"
	"starvault/core/vault"
)

func TestTrayLine(t *testing.T) {
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.Local)
	sum := func(total int, by map[domain.Status]int, f func(*vault.Summary)) vault.Summary {
		s := vault.Summary{Counts: index.Counts{Total: total, ByStatus: by}, Active: []int64{}}
		if f != nil {
			f(&s)
		}
		return s
	}
	cases := []struct {
		s    vault.Summary
		want string
	}{
		{sum(0, map[domain.Status]int{}, nil), "No repos yet"},
		{sum(1287, map[domain.Status]int{domain.StatusSafe: 1287}, nil), "1,287 repos · all safe"},
		{sum(1284, map[domain.Status]int{domain.StatusSafe: 37, domain.StatusUpdating: 1247}, func(s *vault.Summary) {
			s.Active, s.Counts.ToDownload = []int64{1, 2, 3, 4}, 1247
		}), "37 of 1,284 safe · downloading 4"},
		{sum(10, map[domain.Status]int{domain.StatusSafe: 8, domain.StatusUpdating: 2}, func(s *vault.Summary) { s.Active = []int64{1, 2} }),
			"10 repos · all safe"}, // routine updates aren't downloads
		{sum(10, map[domain.Status]int{domain.StatusSafe: 8, domain.StatusNeedsOK: 1, domain.StatusCantUpdate: 1}, nil), "All safe except 2"},
		{sum(10, map[domain.Status]int{domain.StatusSafe: 10}, func(s *vault.Summary) { s.PausedUntil = now.Add(time.Hour) }), "Paused until 10:00"},
		{sum(10, map[domain.Status]int{domain.StatusSafe: 10}, func(s *vault.Summary) { s.PausedUntil = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC) }),
			"Paused until you resume"},
		{sum(10, map[domain.Status]int{domain.StatusSafe: 10}, func(s *vault.Summary) { s.Offline = true }), "Offline · updates resume when you're back online"},
	}
	for _, c := range cases {
		if got := trayLine(c.s, now); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
	attention := sum(3, map[domain.Status]int{domain.StatusSafe: 2, domain.StatusCantUpdate: 1}, nil)
	gone := sum(3, map[domain.Status]int{domain.StatusSafe: 2, domain.StatusGone: 1}, nil)
	if trayIconFor(attention, now) != trayAttention || trayIconFor(gone, now) != trayNormal {
		t.Error("only things the user can act on badge the icon; gone doesn't")
	}
}

func TestTrayIcons(t *testing.T) {
	for _, kind := range []string{trayNormal, trayAttention, trayPaused} {
		tmpl, colour := trayIcons(kind)
		for _, b := range [][]byte{tmpl, colour} {
			img, err := png.Decode(bytes.NewReader(b))
			if err != nil {
				t.Fatalf("%s: %v", kind, err)
			}
			w := img.Bounds().Dx()
			_, _, _, a := img.At(w/2, w/2).RGBA()
			_, _, _, corner := img.At(0, w-1).RGBA()
			if a == 0 || corner != 0 {
				t.Errorf("%s: the star should fill the middle and leave the corner clear", kind)
			}
		}
	}
	if count(1287) != "1,287" || count(12) != "12" || count(1000000) != "1,000,000" {
		t.Error("thousands separators")
	}
}
