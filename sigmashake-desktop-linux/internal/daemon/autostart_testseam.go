package daemon

import (
	"errors"
	"fmt"
)

var ErrPortalStubbedForTest = errors.New("the XDG Background portal is stubbed in tests")

func StubBackgroundPortalForTest() (restore func()) {
	oldOpen, oldReq := openPortalConn, requestBackgroundFn
	openPortalConn = func() (portalConn, error) { return nil, ErrPortalStubbedForTest }
	requestBackgroundFn = func(bool) error {
		return fmt.Errorf("%w (%w)", ErrPortalUnavailable, ErrPortalStubbedForTest)
	}
	return func() { openPortalConn, requestBackgroundFn = oldOpen, oldReq }
}
