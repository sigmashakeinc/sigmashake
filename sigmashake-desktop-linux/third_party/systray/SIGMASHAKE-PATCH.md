# SigmaShake patch to fyne.io/systray

Upstream: fyne.io/systray v1.12.2 (the newest release). License: see LICENSE.

This copy is for Linux only. It keeps the files that a Linux build needs. The
macOS and Windows files, the example, the Makefile and the upstream tests are
removed.

One change, in `systray.go`, function `systrayMenuItemSelected`: the function
now holds the read lock of `menuItemsLock` until the send on `ClickedCh` ends.

Reason: `(*MenuItem).Remove` closes `ClickedCh` under the write lock. In the
upstream code a click could look up the item, drop the lock, and then send on a
channel that `Remove` had just closed. That send panics in a library goroutine.
The send is a `select` with a `default` case, so it never blocks and the lock is
held for a short time only.

Test: `systray_click_race_test.go`. This directory is a nested Go module, so
`go test ./...` in the parent module does not run it. The parent test
`test/thirdparty` runs it.

Remove this copy, the `replace` line in `../../go.mod`, the allowlist entry in
`test/dependencies`, the skip in `test/scalability`, and `test/thirdparty` when
an upstream release fixes the race.
