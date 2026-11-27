package cmd

import (
	"fmt"
	"runtime/debug"

	"github.com/spf13/cobra"
)

// versionLine formats build info, falling back to module info for go install.
func versionLine(v BuildInfo) string {
	if v.Version == "" {
		v.Version = "(devel)"
		if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
			v.Version = bi.Main.Version
		}
	}
	if v.Commit == "" {
		v.Commit = "none"
	}
	if v.Date == "" {
		v.Date = "unknown"
	}
	return fmt.Sprintf("dittybag %s (%s, %s)", v.Version, v.Commit, v.Date)
}

func newVersionCmd(v BuildInfo) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the dittybag version",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			fmt.Fprintln(cmd.OutOrStdout(), versionLine(v))
		},
	}
}
