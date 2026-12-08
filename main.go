package main

import (
	"fmt"
	"os"

	"gh-flow/cmd"
)

func main() {
	if err := cmd.NewRoot(cmd.DefaultDeps()).Execute(); err != nil {
		fmt.Fprintln(os.Stderr, cmd.SanitizeError(err.Error()))
		os.Exit(1)
	}
}
