package version

import "fmt"

var (
	Version = "dev"
	Commit  = "none"
	Built   = "unknown"
)

func Build() string {
	return fmt.Sprintf("version=%s commit=%s built=%s", Version, Commit, Built)
}
