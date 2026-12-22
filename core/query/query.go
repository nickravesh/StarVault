// Package query parses the Find grammar shared by the library and the CLI
// (docs/redesign/02-product-spec.md §3.2).
//
//	charm owner:charmbracelet topic:tui lang:go from:@maya-dev from:added
//	is:gone is:held is:cant-update is:current-only is:unstarred
//	size:>1gb starred:<2020 pushed:>2026-01 -is:gone "exact phrase"
//
// Unknown keys are treated as plain words, so "c++:" or "http://x" still
// search as text.
package query

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Query is a parsed Find query: every term must match.
type Query struct {
	Terms []Term
}

// Term is one word or token. Key is "" for plain words.
type Term struct {
	Neg   bool
	Key   string
	Value string

	// Set for size: terms.
	Op    string // one of < <= > >= =
	Bytes int64

	// Set for starred: and pushed: terms: the half-open period [From, To).
	From, To time.Time
}

// Keys understood as tokens.
var keys = map[string]bool{"owner": true, "topic": true, "lang": true, "from": true, "is": true, "size": true, "starred": true, "pushed": true}

// IsValues are the values understood after "is:".
var IsValues = map[string]bool{
	"safe": true, "updating": true, "held": true, "needs-ok": true, "cant-update": true, "gone": true,
	"current-only": true, "full-history": true, "unstarred": true, "unfollowed": true,
	// Recognised, but nothing has these facts until later phases.
	"changed": true, "preserved": true, "lfs": true,
}

// Parse parses s. It never fails: anything it can't read as a token is a
// plain word. Problems are reported in Notes for the UI to show.
func Parse(s string) (q Query, notes []string) {
	for _, raw := range split(s) {
		t := Term{}
		if strings.HasPrefix(raw, "-") && len(raw) > 1 {
			t.Neg = true
			raw = raw[1:]
		}
		key, val, ok := strings.Cut(raw, ":")
		key = strings.ToLower(key)
		if ok && keys[key] && val != "" {
			t.Key, t.Value = key, val
			if note := t.parseValue(); note != "" {
				notes = append(notes, note)
				continue
			}
		} else {
			t.Value = strings.Trim(raw, `"`)
			if t.Value == "" {
				continue
			}
		}
		q.Terms = append(q.Terms, t)
	}
	return q, notes
}

func (t *Term) parseValue() string {
	switch t.Key {
	case "is":
		t.Value = strings.ToLower(t.Value)
		if !IsValues[t.Value] {
			return fmt.Sprintf("is:%s isn't a known filter", t.Value)
		}
	case "from":
		t.Value = strings.ToLower(strings.TrimPrefix(t.Value, "@"))
	case "owner", "topic", "lang":
		t.Value = strings.ToLower(t.Value)
	case "size":
		op, rest := splitOp(t.Value)
		b, err := parseBytes(rest)
		if err != nil {
			return fmt.Sprintf("size:%s isn't a size like >1gb", t.Value)
		}
		t.Op, t.Bytes = op, b
	case "starred", "pushed":
		op, rest := splitOp(t.Value)
		from, to, err := parsePeriod(rest)
		if err != nil {
			return fmt.Sprintf("%s:%s isn't a date like <2020 or >2026-01", t.Key, t.Value)
		}
		t.Op, t.From, t.To = op, from, to
	}
	return ""
}

// split breaks s on spaces, keeping "quoted phrases" (and key:"quoted
// values") together.
func split(s string) []string {
	var out []string
	var b strings.Builder
	inQuote := false
	for _, r := range s {
		switch {
		case r == '"':
			inQuote = !inQuote
			b.WriteRune(r)
		case unicode.IsSpace(r) && !inQuote:
			if b.Len() > 0 {
				out = append(out, b.String())
				b.Reset()
			}
		default:
			b.WriteRune(r)
		}
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	for i, w := range out {
		if k, v, ok := strings.Cut(w, ":"); ok {
			out[i] = k + ":" + strings.Trim(v, `"`)
		}
	}
	return out
}

func splitOp(s string) (op, rest string) {
	for _, o := range []string{"<=", ">=", "<", ">", "="} {
		if strings.HasPrefix(s, o) {
			return o, s[len(o):]
		}
	}
	return "=", s
}

func parseBytes(s string) (int64, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	mult := int64(1)
	for _, u := range []struct {
		suffix string
		m      int64
	}{{"tb", 1 << 40}, {"gb", 1 << 30}, {"mb", 1 << 20}, {"kb", 1 << 10}, {"t", 1 << 40}, {"g", 1 << 30}, {"m", 1 << 20}, {"k", 1 << 10}, {"b", 1}} {
		if strings.HasSuffix(s, u.suffix) {
			mult, s = u.m, strings.TrimSuffix(s, u.suffix)
			break
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 {
		return 0, fmt.Errorf("bad size")
	}
	return int64(f * float64(mult)), nil
}

// parsePeriod reads 2020, 2020-05 or 2020-05-17 as a half-open UTC period.
func parsePeriod(s string) (from, to time.Time, err error) {
	for _, l := range []struct {
		layout string
		next   func(time.Time) time.Time
	}{
		{"2006-01-02", func(t time.Time) time.Time { return t.AddDate(0, 0, 1) }},
		{"2006-01", func(t time.Time) time.Time { return t.AddDate(0, 1, 0) }},
		{"2006", func(t time.Time) time.Time { return t.AddDate(1, 0, 0) }},
	} {
		if t, e := time.Parse(l.layout, s); e == nil {
			return t, l.next(t), nil
		}
	}
	return time.Time{}, time.Time{}, fmt.Errorf("bad date")
}
