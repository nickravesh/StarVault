package diskguard

import (
	"errors"
	"os"
	"testing"
)

const gb = int64(1) << 30

func TestMargin(t *testing.T) {
	cases := map[int64]int64{
		100 * gb:  10 * gb, // 5% would be 5 GB; minimum 10 GB
		500 * gb:  25 * gb, // 5%
		2000 * gb: 50 * gb, // capped
	}
	for total, want := range cases {
		if got := Margin(total); got != want {
			t.Errorf("Margin(%d GB) = %d GB, want %d GB", total/gb, got/gb, want/gb)
		}
	}
}

func TestReserve(t *testing.T) {
	free := 40 * gb
	g := NewWithStat("/", func(string) (Space, error) { return Space{Free: free, Total: 500 * gb}, nil }) // margin 25 GB
	a, err := g.Reserve(10 * gb)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Reserve(10 * gb); err == nil {
		t.Fatal("40 free - 10 reserved - 10 = 20 < 25 margin: should refuse")
	}
	var nr *ErrNoRoom
	if _, err := g.Reserve(6 * gb); !errors.As(err, &nr) {
		t.Fatalf("want ErrNoRoom, got %v", err)
	}
	if err := g.Fits(4*gb, a); err != nil {
		t.Errorf("own reservation shouldn't count against itself: %v", err)
	}
	a.Release()
	a.Release() // twice is harmless
	if _, err := g.Reserve(15 * gb); err != nil {
		t.Errorf("after release: %v", err)
	}
}

func TestStatReal(t *testing.T) {
	sp, err := Stat(os.TempDir())
	if err != nil || sp.Total <= 0 || sp.Free <= 0 || sp.Free > sp.Total {
		t.Fatalf("Stat = %+v, %v", sp, err)
	}
}

func TestFixedMargin(t *testing.T) {
	g := NewWithStat("/", func(string) (Space, error) { return Space{Free: 8 << 30, Total: 500 << 30}, nil })
	if _, err := g.Reserve(1 << 20); err == nil {
		t.Fatal("8 GB free on a 500 GB disk is under the 25 GB margin")
	}
	g.WithMargin(1 << 30)
	r, err := g.Reserve(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	r.Release()
	if _, m, _, _ := g.Status(); m != 1<<30 {
		t.Errorf("status margin %d", m)
	}
}
