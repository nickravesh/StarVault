package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// Opener is an app that can open a repo folder. The list is closed: the UI
// passes an id from it, never a command (system design §3.4).
type Opener struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type editor struct {
	id, name string
	macApp   string // app bundle name on macOS
	cli      string // command on PATH elsewhere
}

var editors = []editor{
	{"vscode", "Visual Studio Code", "Visual Studio Code", "code"},
	{"cursor", "Cursor", "Cursor", "cursor"},
	{"zed", "Zed", "Zed", "zed"},
	{"sublime", "Sublime Text", "Sublime Text", "subl"},
}

// SystemOpener opens the folder with the system's default app.
var SystemOpener = Opener{ID: "system", Name: systemName()}

func systemName() string {
	switch runtime.GOOS {
	case "darwin":
		return "Finder"
	case "windows":
		return "File Explorer"
	default:
		return "Files"
	}
}

// Openers lists the editors found on this machine, then the system opener.
func Openers() []Opener {
	var out []Opener
	for _, e := range editors {
		if _, ok := e.locate(); ok {
			out = append(out, Opener{ID: e.id, Name: e.name})
		}
	}
	return append(out, SystemOpener)
}

// macAppDirs are where macOS apps are installed.
func macAppDirs() []string {
	dirs := []string{"/Applications"}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "Applications"))
	}
	return dirs
}

// locate returns how to launch the editor: an app bundle path on macOS,
// otherwise a command path.
func (e editor) locate() (string, bool) {
	if runtime.GOOS == "darwin" {
		for _, d := range macAppDirs() {
			p := filepath.Join(d, e.macApp+".app")
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				return p, true
			}
		}
		return "", false
	}
	p, err := exec.LookPath(e.cli)
	return p, err == nil
}

// ErrUnknownOpener means the opener id isn't in the list.
var ErrUnknownOpener = errors.New("unknown opener")

// Open opens dir with the opener whose id is given. dir must be absolute.
func Open(id, dir string) error {
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("not an absolute path: %q", dir)
	}
	if id == "" || id == SystemOpener.ID {
		return openWithSystem(dir)
	}
	for _, e := range editors {
		if e.id != id {
			continue
		}
		loc, ok := e.locate()
		if !ok {
			return fmt.Errorf("%s isn't installed", e.name)
		}
		if runtime.GOOS == "darwin" {
			return start("open", "-a", loc, dir)
		}
		return start(loc, dir)
	}
	return ErrUnknownOpener
}

func openWithSystem(dir string) error {
	switch runtime.GOOS {
	case "darwin":
		return start("open", dir)
	case "windows":
		return start("explorer.exe", dir)
	default:
		return start("xdg-open", dir)
	}
}

// Reveal shows path in the file manager, selected where the OS allows.
func Reveal(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("not an absolute path: %q", path)
	}
	switch runtime.GOOS {
	case "darwin":
		return start("open", "-R", path)
	case "windows":
		return start("explorer.exe", "/select,"+path)
	default:
		return start("xdg-open", filepath.Dir(path))
	}
}

// OpenTerminal opens a terminal window in dir.
func OpenTerminal(dir string) error {
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("not an absolute path: %q", dir)
	}
	switch runtime.GOOS {
	case "darwin":
		return start("open", "-a", "Terminal", dir)
	case "windows":
		if wt, err := exec.LookPath("wt.exe"); err == nil {
			return start(wt, "-d", dir)
		}
		return errors.New("Windows Terminal isn't installed")
	default:
		for _, t := range [][]string{
			{"x-terminal-emulator", "--working-directory=" + dir},
			{"gnome-terminal", "--working-directory=" + dir},
			{"konsole", "--workdir", dir},
			{"xfce4-terminal", "--working-directory=" + dir},
		} {
			if p, err := exec.LookPath(t[0]); err == nil {
				return start(p, t[1:]...)
			}
		}
		return errors.New("no terminal app found")
	}
}

// start launches a program without a shell and without waiting for it.
func start(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // reap it
	return nil
}
