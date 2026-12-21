//go:build darwin

package secretstore

import "github.com/sigmashakeinc/ssg-go/internal/hostguard"

func defaultOSBackend(_ string) osBackend { return newSecurityBackend(hostguard.Forbid) }
