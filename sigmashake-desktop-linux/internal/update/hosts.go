package update

import (
	"net/url"
	"strings"
)

const (
	githubHost        = "github.com"
	githubAssetSuffix = ".githubusercontent.com"
)

func ReleaseHostAllowed(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" {
		return false
	}
	if port := u.Port(); port != "" && port != "443" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == githubHost {
		return true
	}
	return strings.HasSuffix(host, githubAssetSuffix) && len(host) > len(githubAssetSuffix)
}
