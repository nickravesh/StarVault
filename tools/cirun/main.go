// Command cirun runs a CI step and, on GitHub Actions, turns its failures
// into annotations. Job logs need a signed-in user even on a public repo;
// annotations don't, so anyone can see why a run failed.
//
//	cirun test ./...        go test, with one annotation per failing test
//	cirun -- <cmd> [args]   any command, with the end of its output on failure
//	cirun notice <title> <file>  the file's text as a notice
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"
)

const (
	maxAnnotations = 10 // GitHub keeps at most 10 errors per step
	tailLines      = 60
	maxMessage     = 6000
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: cirun test <packages> | cirun -- <command> | cirun notice <title> <file>")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "test":
		os.Exit(runTests(os.Args[2:]))
	case "--":
		os.Exit(runCommand(os.Args[2:]))
	case "notice":
		if len(os.Args) != 4 {
			fmt.Fprintln(os.Stderr, "usage: cirun notice <title> <file>")
			os.Exit(2)
		}
		b, err := os.ReadFile(os.Args[3])
		if err != nil {
			annotate("error", os.Args[2], err.Error())
			os.Exit(1)
		}
		annotate("notice", os.Args[2], string(b))
	default:
		fmt.Fprintln(os.Stderr, "cirun: unknown mode", os.Args[1])
		os.Exit(2)
	}
}

// runCommand runs a command with its output passed through, and keeps the
// last lines to annotate if it fails.
func runCommand(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "cirun: no command")
		return 2
	}
	tail := &tailWriter{max: tailLines}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = io.MultiWriter(os.Stdout, tail)
	cmd.Stderr = io.MultiWriter(os.Stderr, tail)
	if err := cmd.Run(); err != nil {
		annotate("error", strings.Join(args, " ")+" failed", tail.String()+"\n"+err.Error())
		if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() > 0 {
			return ee.ExitCode()
		}
		return 1
	}
	return 0
}

// event is one line of `go test -json` (cmd/test2json), including the
// build events that Go 1.24 added.
type event struct {
	Action     string
	Package    string
	Test       string
	Output     string
	Elapsed    float64
	ImportPath string
}

func runTests(args []string) int {
	cmd := exec.Command("go", append([]string{"test", "-json"}, args...)...)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := cmd.Start(); err != nil {
		annotate("error", "go test didn't start", err.Error())
		return 1
	}

	outputs := map[string]*strings.Builder{} // package + test → output
	failedChild := map[string]bool{}         // a subtest failed under this test
	annotated := 0
	key := func(pkg, test string) string { return pkg + "\x00" + test }
	add := func(k, s string) {
		b := outputs[k]
		if b == nil {
			b = &strings.Builder{}
			outputs[k] = b
		}
		b.WriteString(s)
	}
	report := func(title, text string) {
		if annotated < maxAnnotations {
			annotate("error", title, lastLines(text, tailLines))
		}
		annotated++
	}

	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var e event
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			fmt.Println(sc.Text())
			continue
		}
		switch e.Action {
		case "build-output":
			add(key(e.ImportPath, "build"), e.Output)
		case "build-fail":
			text := outputs[key(e.ImportPath, "build")].String()
			fmt.Print(text)
			report("build failed: "+e.ImportPath, text)
			pkg, _, _ := strings.Cut(e.ImportPath, " ")
			failedChild[pkg] = true
		case "output":
			add(key(e.Package, e.Test), e.Output)
		case "pass", "skip":
			if e.Test == "" {
				fmt.Printf("ok   %s %.1fs\n", e.Package, e.Elapsed)
			}
			delete(outputs, key(e.Package, e.Test))
		case "fail":
			text := outputs[key(e.Package, e.Test)].String()
			if e.Test == "" {
				fmt.Print(text)
				fmt.Printf("FAIL %s %.1fs\n", e.Package, e.Elapsed)
				// A package can fail with no failing test: a panic outside
				// a test, a timeout, or a cleanup error after the tests.
				// A timeout's panic is in the output of the test that was
				// still running, which never gets an end event.
				if !failedChild[e.Package] {
					if crash := unfinished(outputs, e.Package); crash != "" {
						report("FAIL "+e.Package, crash)
					} else {
						report("FAIL "+e.Package, text)
					}
				}
				continue
			}
			fmt.Printf("--- FAIL %s %s (%.1fs)\n", path.Base(e.Package), e.Test, e.Elapsed)
			fmt.Print(text)
			failedChild[e.Package] = true
			if !failedChild[key(e.Package, e.Test)] {
				report(path.Base(e.Package)+"."+e.Test+" failed", text)
			}
			for t := e.Test; strings.Contains(t, "/"); {
				t = t[:strings.LastIndex(t, "/")]
				failedChild[key(e.Package, t)] = true
			}
		}
	}
	err = cmd.Wait()
	if annotated > maxAnnotations {
		annotate("error", "more failures", fmt.Sprintf("%d more failures weren't annotated; see the job log", annotated-maxAnnotations))
	}
	if err != nil {
		return 1
	}
	return 0
}

// unfinished finds a panic in the output of a package's tests that started
// but never ended, and shortens it to what explains it: the panic and the
// tests that were running, then the goroutines in this module's code. A
// whole goroutine dump is far longer than an annotation.
func unfinished(outputs map[string]*strings.Builder, pkg string) string {
	var text string
	for k, b := range outputs {
		p, test, _ := strings.Cut(k, "\x00")
		if p == pkg && test != "" && strings.Contains(b.String(), "panic: ") {
			text = b.String()
			break
		}
	}
	i := strings.Index(text, "panic: ")
	if i < 0 {
		return ""
	}
	blocks := strings.Split(strings.ReplaceAll(text[i:], "\r\n", "\n"), "\n\n")
	out := blocks[0]
	module := strings.SplitN(pkg, "/", 2)[0] + "/"
	for _, g := range blocks[1:] {
		if !strings.Contains(g, module) {
			continue
		}
		if len(out)+len(g)+2 > maxMessage-40 {
			out += "\n\n… more goroutines in the job log"
			break
		}
		out += "\n\n" + g
	}
	return out
}

// annotate prints a workflow command when running on GitHub Actions, and
// otherwise just the title.
func annotate(level, title, message string) {
	if len(message) > maxMessage {
		message = "…" + message[len(message)-maxMessage:]
	}
	if os.Getenv("GITHUB_ACTIONS") != "true" {
		fmt.Fprintf(os.Stderr, "[%s] %s\n", level, title)
		return
	}
	fmt.Printf("::%s title=%s::%s\n", level, escapeProperty(title), escapeData(message))
}

func escapeData(s string) string {
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(s)
}

func escapeProperty(s string) string {
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C").Replace(s)
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = append([]string{"…"}, lines[len(lines)-n:]...)
	}
	return strings.Join(lines, "\n")
}

// tailWriter keeps the last max lines written to it.
type tailWriter struct {
	max   int
	lines []string
	part  string
}

func (t *tailWriter) Write(p []byte) (int, error) {
	s := t.part + string(p)
	parts := strings.Split(s, "\n")
	t.part = parts[len(parts)-1]
	t.lines = append(t.lines, parts[:len(parts)-1]...)
	if len(t.lines) > t.max {
		t.lines = t.lines[len(t.lines)-t.max:]
	}
	return len(p), nil
}

func (t *tailWriter) String() string {
	s := strings.Join(t.lines, "\n")
	if t.part != "" {
		s += "\n" + t.part
	}
	return s
}
