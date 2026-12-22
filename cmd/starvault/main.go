// Command starvault is StarVault's command line (core/cli). It's a program of
// its own because a Windows app with a window can't print to the terminal
// that started it.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"time"

	"starvault/core/cli"
	"starvault/core/platform"
)

func main() {
	dir, err := platform.DataDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	st, err := os.Stdout.Stat()
	code := cli.Run(ctx, os.Args[1:], cli.Env{
		Stdout: os.Stdout, Stderr: os.Stderr, Terminal: err == nil && st.Mode()&os.ModeCharDevice != 0,
		DataDir: dir, Opener: platform.Apps{}, Now: time.Now,
	})
	stop()
	os.Exit(code)
}
