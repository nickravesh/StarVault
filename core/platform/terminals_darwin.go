package platform

// terminals on macOS. Terminal is always there. The last three take a
// folder only on their command line, so each open starts a new copy.
func terminals() []app {
	return []app{
		{id: "terminal", name: "Terminal", mac: []string{"Terminal"}},
		{id: "iterm", name: "iTerm", mac: []string{"iTerm"}},
		{id: "ghostty", name: "Ghostty", mac: []string{"Ghostty"}},
		{id: "warp", name: "Warp", mac: []string{"Warp"}},
		{id: "wezterm", name: "WezTerm", mac: []string{"WezTerm"}, args: []string{"start", "--cwd", "{path}"}, fresh: true},
		{id: "kitty", name: "kitty", mac: []string{"kitty"}, args: []string{"--directory", "{path}"}, fresh: true},
		{id: "alacritty", name: "Alacritty", mac: []string{"Alacritty"}, args: []string{"--working-directory", "{path}"}, fresh: true},
	}
}

func startConsole(name, dir string, args ...string) error { return startIn(dir, name, args...) }
