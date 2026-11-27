package main

import (
	"os"

	"github.com/Andr0id88/dittybag/cmd"
)

// Set by ldflags at release time.
var (
	version = ""
	commit  = ""
	date    = ""
)

func main() {
	os.Exit(cmd.Execute(cmd.BuildInfo{Version: version, Commit: commit, Date: date}))
}
