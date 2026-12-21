//go:build !darwin

package ccusage

import (
	"context"
	"errors"
)

const keychainSupportedDefault = false

func runSecurity(_ context.Context, _, _ string) ([]byte, error) {
	return nil, errors.New(keychainReasonNoSupport)
}

func writeSecurity(_ context.Context, _, _ string, _ []byte) error {
	return errors.New(keychainReasonNoSupport)
}

func runPSEnv(_ context.Context) ([]byte, error) {
	return nil, errors.New(keychainReasonNoSupport)
}
