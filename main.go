package main

import (
	"fmt"
	"os"

	"gh-mate/cmd"
)

func main() {
	if err := cmd.NewRoot(cmd.DefaultDeps()).Execute(); err != nil {
		fmt.Fprintln(os.Stderr, cmd.SanitizeError(err.Error()))
		os.Exit(1)
	}
}
