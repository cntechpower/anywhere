package main

import (
	"os"
)

var version = "dev"

func main() {
	root, app := newRootCmd(os.Stdout, os.Stderr, "")
	root.Version = version
	if err := root.Execute(); err != nil {
		writeError(os.Stderr, app.jsonMode(), err)
		os.Exit(exitCodeFor(err))
	}
}
