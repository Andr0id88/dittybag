// Package cmd defines the dittybag command line.
package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

// BuildInfo describes the running binary.
type BuildInfo struct{ Version, Commit, Date string }

func newRootCmd(v BuildInfo) *cobra.Command {
	root := &cobra.Command{
		Use:           "dittybag",
		Short:         "Manage the tools on a Kubernetes workstation",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(newVersionCmd(v))
	return root
}

// Execute runs the CLI and returns the process exit code.
func Execute(v BuildInfo) int {
	if err := newRootCmd(v).Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}
