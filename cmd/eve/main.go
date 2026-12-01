package main

import (
	"context"
	"fmt"
	"github.com/neoscrib/eve-cli/internal/cli"
	"os"
	"os/signal"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	root, e := cli.New(os.Stdout, os.Stderr)
	if e == nil {
		e = root.ExecuteContext(ctx)
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, "eve:", e)
		os.Exit(cli.ExitCode(e))
	}
}
