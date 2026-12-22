package platform

import "os/exec"

// terminals on Windows. Windows 10 doesn't come with Windows Terminal, so
// the shells it does come with are here too.
func terminals() []app {
	return []app{
		{id: "wt", name: "Windows Terminal", cli: []string{"wt.exe"}, args: []string{"-d", "{path}"}},
		{id: "pwsh", name: "PowerShell 7", cli: []string{"pwsh.exe"}, args: []string{"-NoExit"}, console: true},
		{id: "powershell", name: "Windows PowerShell", cli: []string{"powershell.exe"}, args: []string{"-NoExit"}, console: true},
		{id: "cmd", name: "Command Prompt", cli: []string{"cmd.exe"}, args: []string{"/K"}, console: true},
		{id: "wezterm", name: "WezTerm", cli: []string{"wezterm-gui.exe"}, args: []string{"start", "--cwd", "{path}"}},
		{id: "alacritty", name: "Alacritty", cli: []string{"alacritty.exe"}, args: []string{"--working-directory", "{path}"}},
	}
}

// startConsole runs a console program in a window of its own, in dir.
// StarVault has no console to lend it, and Go gives a program it starts
// empty input, which a shell would take as the end of the session; conhost
// opens a console for it instead.
func startConsole(name, dir string, args ...string) error {
	conhost, err := exec.LookPath("conhost.exe")
	if err != nil {
		return err
	}
	return startIn(dir, conhost, append([]string{name}, args...)...)
}
