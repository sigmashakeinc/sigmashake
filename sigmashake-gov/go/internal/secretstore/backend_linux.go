//go:build linux

package secretstore

import "github.com/sigmashakeinc/ssg-go/internal/hostguard"

func defaultOSBackend(_ string) osBackend { return newSecretToolBackend(hostguard.Forbid) }
