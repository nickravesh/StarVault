//go:build !darwin && !windows

package platform

import (
	"os"
	"path/filepath"
)

// terminals on Linux: the user's $TERMINAL, the desktop's own, then others.
// The first two have no option for the folder that's sure to work, so they
// start in it.
func terminals() []app {
	var out []app
	if t := os.Getenv("TERMINAL"); t != "" {
		out = append(out, app{id: "env", name: filepath.Base(t), cli: []string{t}, args: []string{}})
	}
	dir := func(id, name, flag string, cli ...string) app {
		return app{id: id, name: name, cli: cli, args: []string{flag + "{path}"}}
	}
	return append(out,
		app{id: "default", name: "Default terminal", cli: []string{"x-terminal-emulator"}, args: []string{}},
		dir("gnome", "GNOME Terminal", "--working-directory=", "gnome-terminal"),
		dir("console", "Console", "--working-directory=", "kgx"),
		dir("ptyxis", "Ptyxis", "--working-directory=", "ptyxis"),
		app{id: "konsole", name: "Konsole", cli: []string{"konsole"}, args: []string{"--workdir", "{path}"}},
		dir("xfce", "Xfce Terminal", "--working-directory=", "xfce4-terminal"),
		dir("ghostty", "Ghostty", "--working-directory=", "ghostty"),
		app{id: "kitty", name: "kitty", cli: []string{"kitty"}, args: []string{"--directory", "{path}"}},
		app{id: "alacritty", name: "Alacritty", cli: []string{"alacritty"}, args: []string{"--working-directory", "{path}"}},
		app{id: "wezterm", name: "WezTerm", cli: []string{"wezterm"}, args: []string{"start", "--cwd", "{path}"}},
		dir("foot", "foot", "--working-directory=", "foot"),
	)
}

func startConsole(name, dir string, args ...string) error { return startIn(dir, name, args...) }
