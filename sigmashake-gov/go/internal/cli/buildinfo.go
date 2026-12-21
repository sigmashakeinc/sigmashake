package cli

import "github.com/sigmashakeinc/ssg-go/internal/buildinfo"

var BuildCommitUnix = ""

func CurrentBuildInfo() buildinfo.Info {
	return buildinfo.Resolve(Version, BuildCommitUnix)
}
