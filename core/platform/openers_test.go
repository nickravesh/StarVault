package platform

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParseCommand(t *testing.T) {
	// This test's own program is one that exists on every system.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	q := `"` + self + `"`
	for in, want := range map[string][]string{
		q:                                  {"{path}"},
		q + ` --flag`:                      {"--flag", "{path}"},
		q + ` {path} --wait`:               {"{path}", "--wait"},
		q + `   --dir={path}  "two words"`: {"--dir={path}", "two words"},
		q + ` 'a "b" c' C:\x\y {path}`:     {`a "b" c`, `C:\x\y`, "{path}"},
		q + ` "" {path}`:                   {"", "{path}"},
		q + ` $HOME ; rm -rf {path} && x`:  {"$HOME", ";", "rm", "-rf", "{path}", "&&", "x"}, // words, not a shell
	} {
		c, err := ParseCommand(in)
		if err != nil || c.Program != self || !reflect.DeepEqual(c.Args, want) {
			t.Errorf("%s: %+v, %v; want %q", in, c, err, want)
		}
	}
	for _, in := range []string{"", "   ", `"open`, "{path}", "{path}/run.sh", "./here {path}", `bin\here`, "no-such-program-here {path}", q + " a\x00b"} {
		if c, err := ParseCommand(in); err == nil {
			t.Errorf("%q was accepted: %+v", in, c)
		}
	}
	c, _ := ParseCommand(q)
	if err := c.Run("relative"); err == nil {
		t.Error("a relative folder was opened")
	}
	if n := c.Name(); n == "" || strings.ContainsAny(n, `/\`) {
		t.Errorf("name %q", n)
	}
}

// A folder's name is one argument, whatever is in it.
func TestWithPath(t *testing.T) {
	odd := `/v/a b/"; rm -rf ~; {path}`
	if got := withPath([]string{"-d", "{path}", "--x={path}"}, odd); !reflect.DeepEqual(got, []string{"-d", odd, "--x=" + odd}) {
		t.Errorf("got %q", got)
	}
	if got := withPath(nil, odd); !reflect.DeepEqual(got, []string{odd}) {
		t.Errorf("got %q", got)
	}
}

// The user's command really runs, with the folder as one argument.
func TestCommandRuns(t *testing.T) {
	if os.Getenv("STARVAULT_TEST_COMMAND") != "" {
		return // the command itself: TestMain has written the file
	}
	self, _ := os.Executable()
	dir := filepath.Join(t.TempDir(), "with a space & more")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "args")
	t.Setenv("STARVAULT_TEST_COMMAND", out)
	c, err := ParseCommand(`"` + self + `" -test.run=TestCommandRuns -- {path}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(dir); err != nil {
		t.Fatal(err)
	}
	for range 200 {
		if b, err := os.ReadFile(out); err == nil && len(b) > 0 {
			if got := strings.Split(string(b), "\n"); got[len(got)-1] != dir {
				t.Errorf("got %q, want %q last", got, dir)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the command didn't run")
}

func TestMain(m *testing.M) {
	if out := os.Getenv("STARVAULT_TEST_COMMAND"); out != "" {
		tmp := out + ".part"
		if os.WriteFile(tmp, []byte(strings.Join(os.Args, "\n")), 0o600) == nil {
			_ = os.Rename(tmp, out)
		}
		return
	}
	os.Exit(m.Run())
}

func TestTerminals(t *testing.T) {
	if runtime.GOOS != "linux" && len(Terminals()) == 0 {
		t.Error("no terminal found, but every Mac and Windows computer has one")
	}
	if err := OpenTerminal("no-such-terminal", t.TempDir()); err != ErrUnknownOpener {
		t.Errorf("got %v", err)
	}
	if err := OpenTerminal("", "relative"); err == nil {
		t.Error("a relative folder was opened")
	}
	seen := map[string]bool{}
	for _, a := range append(editors, terminals()...) {
		if seen[a.id] || a.id == "" || a.name == "" || a.id == CustomOpener || a.id == SystemOpener.ID {
			t.Errorf("bad or repeated id %q", a.id)
		}
		seen[a.id] = true
	}
}
