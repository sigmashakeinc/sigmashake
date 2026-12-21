//go:build !windows

package terminal

import "errors"

const inferenceKeySealed = false

var errInferenceKeyNoSeal = errors.New("this platform does not protect the API key with the OS")

func sealInferenceKey(string) (string, error) { return "", errInferenceKeyNoSeal }

func openInferenceKey(string) (string, error) { return "", errInferenceKeyNoSeal }
