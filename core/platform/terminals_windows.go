package platform

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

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
// StarVault has no console to lend it, so Windows opens one. os/exec can't be
// used: it always hands a program its own input and output, and a shell with
// empty input ends at once. Without them it uses its console's.
func startConsole(name, dir string, args ...string) error {
	app, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{name}, args...)))
	if err != nil {
		return err
	}
	var in *uint16
	if dir != "" {
		if in, err = windows.UTF16PtrFromString(dir); err != nil {
			return err
		}
	}
	si := windows.StartupInfo{Cb: uint32(unsafe.Sizeof(windows.StartupInfo{}))}
	var pi windows.ProcessInformation
	const flags = windows.CREATE_NEW_CONSOLE | windows.CREATE_UNICODE_ENVIRONMENT
	if err := windows.CreateProcess(app, line, nil, nil, false, flags, nil, in, &si, &pi); err != nil {
		return err
	}
	windows.CloseHandle(pi.Thread)
	windows.CloseHandle(pi.Process)
	return nil
}
