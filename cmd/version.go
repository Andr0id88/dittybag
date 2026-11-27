package cmd

import (
	"fmt"
	"runtime/debug"

	"github.com/spf13/cobra"
)

// fillFromBuildInfo fills empty fields from the module build info, which is
// what a go install build carries instead of ldflags.
func fillFromBuildInfo(v BuildInfo, bi *debug.BuildInfo) BuildInfo {
	if bi == nil {
		return v
	}
	if v.Version == "" {
		v.Version = bi.Main.Version
	}
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			if v.Commit == "" {
				v.Commit = s.Value
				if len(v.Commit) > 7 {
					v.Commit = v.Commit[:7]
				}
			}
		case "vcs.time":
			if v.Date == "" {
				v.Date = s.Value
			}
		}
	}
	return v
}

// readBuildInfo is debug.ReadBuildInfo; tests replace it.
var readBuildInfo = debug.ReadBuildInfo

// withBuildInfo is v completed from the running binary's module build info.
func withBuildInfo(v BuildInfo) BuildInfo {
	if bi, ok := readBuildInfo(); ok {
		v = fillFromBuildInfo(v, bi)
	}
	return v
}

// selfUpdateVersion is the version self-update compares against: the ldflags
// version of a release build, the module version of a go install build.
func selfUpdateVersion(v BuildInfo) string { return withBuildInfo(v).Version }

// versionLine formats build info, falling back to module info for go install.
func versionLine(v BuildInfo) string {
	v = withBuildInfo(v)
	if v.Version == "" {
		v.Version = "(devel)"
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
