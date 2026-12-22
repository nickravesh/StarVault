package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Opener is an app that can open a repo folder. The list is closed: the UI
// passes an id from it, never a command (system design §3.4). The one
// exception is the user's own command, from Settings (command.go).
type Opener struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// app is an editor or a terminal StarVault knows how to find.
type app struct {
	id, name string
	mac      []string // app bundle names on macOS
	cli      []string // commands on PATH elsewhere, and in jetbrainsDirs
	// args are what to run it with; {path} is the folder. Without any, the
	// folder is the only argument.
	args []string
	// fresh starts a new copy of a macOS app: these take a folder only from
	// their command line, which a running copy never sees.
	fresh bool
	// console marks a Windows console program, which needs a console
	// window to run in.
	console bool
}

var editors = []app{
	{id: "vscode", name: "Visual Studio Code", mac: []string{"Visual Studio Code"}, cli: []string{"code"}},
	{id: "cursor", name: "Cursor", mac: []string{"Cursor"}, cli: []string{"cursor"}},
	{id: "zed", name: "Zed", mac: []string{"Zed"}, cli: []string{"zed", "zeditor"}},
	{id: "sublime", name: "Sublime Text", mac: []string{"Sublime Text"}, cli: []string{"subl"}},
	{id: "windsurf", name: "Windsurf", mac: []string{"Windsurf"}, cli: []string{"windsurf"}},
	{id: "vscodium", name: "VSCodium", mac: []string{"VSCodium"}, cli: []string{"codium"}},
	{id: "idea", name: "IntelliJ IDEA", mac: []string{"IntelliJ IDEA", "IntelliJ IDEA Ultimate", "IntelliJ IDEA CE", "IntelliJ IDEA Community Edition"}, cli: []string{"idea", "idea64"}},
	{id: "goland", name: "GoLand", mac: []string{"GoLand"}, cli: []string{"goland", "goland64"}},
	{id: "pycharm", name: "PyCharm", mac: []string{"PyCharm", "PyCharm Professional Edition", "PyCharm CE", "PyCharm Community Edition"}, cli: []string{"pycharm", "pycharm64"}},
	{id: "webstorm", name: "WebStorm", mac: []string{"WebStorm"}, cli: []string{"webstorm", "webstorm64"}},
	{id: "rustrover", name: "RustRover", mac: []string{"RustRover"}, cli: []string{"rustrover", "rustrover64"}},
	{id: "clion", name: "CLion", mac: []string{"CLion"}, cli: []string{"clion", "clion64"}},
	{id: "phpstorm", name: "PhpStorm", mac: []string{"PhpStorm"}, cli: []string{"phpstorm", "phpstorm64"}},
	{id: "rubymine", name: "RubyMine", mac: []string{"RubyMine"}, cli: []string{"rubymine", "rubymine64"}},
	{id: "rider", name: "Rider", mac: []string{"Rider"}, cli: []string{"rider", "rider64"}},
	{id: "studio", name: "Android Studio", mac: []string{"Android Studio"}, cli: []string{"studio", "studio64", "android-studio"}},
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
func Openers() []Opener { return append(found(editors), SystemOpener) }

// Terminals lists the terminals found on this machine, the usual one first.
func Terminals() []Opener { return found(terminals()) }

func found(apps []app) []Opener {
	out := []Opener{}
	for _, a := range apps {
		if _, ok := a.locate(); ok {
			out = append(out, Opener{ID: a.id, Name: a.name})
		}
	}
	return out
}

// macAppDirs are where macOS apps are installed.
func macAppDirs() []string {
	dirs := []string{"/Applications", "/Applications/Utilities", "/System/Applications/Utilities"}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "Applications"))
	}
	return dirs
}

// jetbrainsDirs are where JetBrains Toolbox and its apps' own installers
// put their commands, which aren't always on PATH.
func jetbrainsDirs() []string {
	var dirs []string
	switch runtime.GOOS {
	case "windows":
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			dirs = append(dirs, filepath.Join(d, "JetBrains", "Toolbox", "scripts"))
			m, _ := filepath.Glob(filepath.Join(d, "Programs", "*", "bin"))
			dirs = append(dirs, m...)
		}
		if d := os.Getenv("ProgramFiles"); d != "" {
			m, _ := filepath.Glob(filepath.Join(d, "JetBrains", "*", "bin"))
			slices.Reverse(m) // the newest version first
			dirs = append(dirs, m...)
			dirs = append(dirs, filepath.Join(d, "Android", "Android Studio", "bin"))
		}
	case "linux":
		if home, err := os.UserHomeDir(); err == nil {
			dirs = append(dirs, filepath.Join(home, ".local", "share", "JetBrains", "Toolbox", "scripts"))
		}
	}
	return dirs
}

// locate returns how to launch the app: an app bundle path on macOS,
// otherwise a command path.
func (a app) locate() (string, bool) {
	if runtime.GOOS == "darwin" {
		for _, name := range a.mac {
			for _, d := range macAppDirs() {
				p := filepath.Join(d, name+".app")
				if st, err := os.Stat(p); err == nil && st.IsDir() {
					return p, true
				}
			}
		}
		return "", false
	}
	for _, c := range a.cli {
		if p, err := exec.LookPath(c); err == nil {
			return p, true
		}
	}
	for _, d := range jetbrainsDirs() {
		for _, c := range a.cli {
			if p, err := exec.LookPath(filepath.Join(d, c)); err == nil {
				return p, true
			}
		}
	}
	return "", false
}

// open opens dir with the app at loc.
func (a app) open(loc, dir string) error {
	args := withPath(a.args, dir)
	if runtime.GOOS != "darwin" {
		// Only a terminal that isn't told the folder starts in it. Windows
		// looks for programs in the folder it's in, and this one is
		// somebody else's.
		switch {
		case a.console:
			return startConsole(loc, dir, args...)
		case a.args != nil && !slices.ContainsFunc(a.args, func(s string) bool { return strings.Contains(s, pathMark) }):
			return startIn(dir, loc, args...)
		}
		return start(loc, args...)
	}
	switch {
	case len(a.args) == 0:
		return start("open", "-a", loc, dir)
	case a.fresh:
		return start("open", append([]string{"-n", "-a", loc, "--args"}, args...)...)
	default:
		return start("open", append([]string{"-a", loc, "--args"}, args...)...)
	}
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
	return openWith(editors, id, dir)
}

func openWith(apps []app, id, dir string) error {
	i := slices.IndexFunc(apps, func(a app) bool { return a.id == id })
	if i < 0 {
		return ErrUnknownOpener
	}
	loc, ok := apps[i].locate()
	if !ok {
		return fmt.Errorf("%s isn't installed", apps[i].name)
	}
	return apps[i].open(loc, dir)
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

// OpenTerminal opens a terminal window in dir: the one whose id is given,
// or the usual one for "".
func OpenTerminal(id, dir string) error {
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("not an absolute path: %q", dir)
	}
	if id == "" {
		all := Terminals()
		if len(all) == 0 {
			return errors.New("no terminal app found")
		}
		id = all[0].ID
	}
	return openWith(terminals(), id, dir)
}

// start launches a program without a shell and without waiting for it.
func start(name string, args ...string) error { return startIn("", name, args...) }

// startIn is start in a folder; "" is StarVault's own.
func startIn(dir, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // reap it
	return nil
}

// Apps opens folders with the apps on this computer: the vault's Opener.
type Apps struct{}

func (Apps) Openers() []Opener               { return Openers() }
func (Apps) Terminals() []Opener             { return Terminals() }
func (Apps) Open(id, dir string) error       { return Open(id, dir) }
func (Apps) Run(c Command, dir string) error { return c.Run(dir) }
func (Apps) Reveal(path string) error        { return Reveal(path) }
func (Apps) Terminal(id, dir string) error   { return OpenTerminal(id, dir) }
