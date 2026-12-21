package rulewatch

import "errors"

var ErrUnsupported = errors.New("rulewatch: no native filesystem-watch backend on this platform")
