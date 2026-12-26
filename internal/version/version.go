package version

import "fmt"

var (
	Version   = "0.3.0"
	Commit    = "dev"
	BuildDate = "unknown"
)

func Full() string {
	return fmt.Sprintf("muxgate %s (commit %s, built %s)", Version, Commit, BuildDate)
}
