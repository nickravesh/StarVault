package query

import (
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	q, notes := Parse(`  bubble owner:CharmBracelet -is:gone from:@Maya-Dev size:>1.5gb pushed:>2026-01 "two words" c++: is:nonsense`)
	if len(notes) != 1 {
		t.Fatalf("notes = %v", notes)
	}
	want := []Term{
		{Value: "bubble"},
		{Key: "owner", Value: "charmbracelet"},
		{Neg: true, Key: "is", Value: "gone"},
		{Key: "from", Value: "maya-dev"},
		{Key: "size", Value: ">1.5gb", Op: ">", Bytes: 1610612736},
		{Key: "pushed", Value: ">2026-01", Op: ">", From: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)},
		{Value: "two words"},
		{Value: "c++:"},
	}
	if len(q.Terms) != len(want) {
		t.Fatalf("got %d terms: %+v", len(q.Terms), q.Terms)
	}
	for i := range want {
		if q.Terms[i] != want[i] {
			t.Errorf("term %d = %+v, want %+v", i, q.Terms[i], want[i])
		}
	}
}

func TestParseEmpty(t *testing.T) {
	for _, s := range []string{"", "   ", `""`, "-"} {
		q, _ := Parse(s)
		if s != "-" && len(q.Terms) != 0 {
			t.Errorf("%q gave %+v", s, q.Terms)
		}
	}
}

func TestPeriods(t *testing.T) {
	q, notes := Parse("starred:<2020 starred:2020-05-17 pushed:nope")
	if len(notes) != 1 || len(q.Terms) != 2 {
		t.Fatalf("terms %+v notes %v", q.Terms, notes)
	}
	if q.Terms[0].Op != "<" || q.Terms[0].From.Year() != 2020 {
		t.Errorf("bad first term %+v", q.Terms[0])
	}
	if d := q.Terms[1].To.Sub(q.Terms[1].From); d != 24*time.Hour {
		t.Errorf("day period = %v", d)
	}
}
