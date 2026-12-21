# SigmaShake Desktop — Wails v2 Port

Go/Wails v2 replacement for the Bun/Electrobun host process. The governance
product (ssg CLI, dashboard SPA, .rules engine), all frontend HTML/CSS, and
the sidecar binaries are **unchanged** — only the desktop host process is
rewritten.

## Architecture

```
┌─────────────────────────────────────────────────────────┐
│  SigmaShakeDesktop (Go/Wails v2)                        │
│                                                          │
│  main.go ─── app.go (bound App struct)                   │
│     │                                                     │
│     ├── internal/daemon/   ssg daemon + ssg serve mgmt   │
│     ├── internal/update/   Ed25519 update verification   │
│     └── internal/tray/     tray menu items + dispatch    │
│                                                          │
│  Windows (Wails webview):                               │
│  ┌──────────────────────┐  ┌─────────────────────────┐  │
│  │ Setup/splash (540×480)│  │ Wizard (1040×760)       │  │
│  │ frontend/setup/       │  │ frontend/wizard/         │  │
│  │ (embedded HTML/CSS)   │  │ (embedded HTML/CSS)      │  │
│  └──────────────────────┘  └─────────────────────────┘  │
│  ┌──────────────────────────────────────────────────┐   │
│  │ Main Dashboard (1280×800)                         │   │
│  │ Loads: http://127.0.0.1:<port>?token=<t>          │   │
│  │ (live HTTP — not bundled; no Wails bindings)      │   │
│  └──────────────────────────────────────────────────┘   │
└─────────────────────────────────────────────────────────┘
         │                          │
  ssg daemon                  ssg serve
  (eval socket)          (dashboard HTTP SPA)
```

## What is reused as-is

| Asset | Notes |
|---|---|
| `shared/desktop-views/setup` | Bundled to `frontend/setup/` by `scripts/bundle-views.ts` (the same page as macOS and Windows) |
| `shared/desktop-views/wizard` | Bundled to `frontend/wizard/` by `scripts/bundle-views.ts` (the same page as macOS and Windows) |
| The `ssg` CLI binary | Unchanged; resolved via `ResolveSsgBinary()` |
| `ssg serve` dashboard SPA | Loaded live at `http://127.0.0.1:<port>`; not bundled |
| Toggle-catalog bundle (wizard JS) | Import from gov package is unchanged at bundle time |

## What is rebuilt (ported to Go)

| Electrobun source | Go equivalent |
|---|---|
| the Electrobun `daemon` module | `internal/daemon/daemon.go` |
| the Electrobun `update-verify` module | `internal/update/update.go` |
| the Electrobun `menus` module | `internal/tray/tray.go` |
| the Electrobun `rpc-types` module | Types in `app.go` |
| the Electrobun `paths` module | `daemon.SigmashakeHome()` |
| the Electrobun `wizard-state` module | `daemon.LoadWizardState()` / `SaveWizardState()` |
| the Electrobun `dashboard-token` module | `daemon.ReadDashboardToken()` |
| the Electrobun `single-instance` module | `daemon.AcquireSingleInstanceLock()` |
| the Electrobun `autostart` module | `daemon.SetAutostart()` |
| the Electrobun `win-job` module | `daemon/spawn_windows.go` (Job Object) |
| the Electrobun `deep-link` module (Windows registry) | TODO — see Stubs section |
| the Electrobun `file-association` module | TODO — see Stubs section |
| Dock badge poll (macOS only) | TODO — CGo required |
| `setup/index.ts` and `wizard/index.ts` RPC glue | The generated sigmashake-framework bridge: `App.Invoke` (`ssfw_bridge.go`, `ssfw_host.go`), events on `EventsEmit("ssfw")` (`ssfw_events.go`) |

## Plugin daemons (vitals, openrig)

After the start of `ssg serve`, the shell starts two plugin daemons as its own children (`internal/daemon/children.go`):

| Daemon | File in `binaries/` | Argument list | Port |
|---|---|---|---|
| vitals | `sigmashake-vitals` | `daemon --no-ui --listen 127.0.0.1:7914` | 7914 |
| openrig | `openrigd` | `--no-ui --log-file <SIGMASHAKE_HOME>/openrigd.log`, env `OPENRIG_ADDR=127.0.0.1:7957` | 7957 |

- The shell stops them when the app quits. If the shell crashes, the kernel ends them (`Pdeathsig`). Nothing runs while the app is closed.
- There is no systemd unit, no autostart entry and no tailnet or non-loopback bind.
- A busy port: the shell asks `/healthz` who holds it. The same daemon is adopted, and the shell never stops it. Any other holder is left alone, and the log gets one line with the next step.
- A daemon file that the install does not hold is skipped with one log line. It never fails the start.
- `scripts/build-publish-linux.sh` builds both files from the monorepo and stages them next to `ssg`. Set `SSG_VITALS_BIN_SRC` or `SSG_OPENRIGD_BIN_SRC` to use a prebuilt file.

## Stubs / TODOs

The first-party source holds no incomplete-item markers (`third_party/` is vendored code).
The most significant stubs:

### Updater — apply (full tarball)

`internal/update/update.go` downloads the full `.tar.gz`, checks its SHA-256
and its Ed25519 signature, and stages it (`update.go:576-597`). The updater
does not use bsdiff. `ApplyUpdate()` checks the SHA-256 again, swaps the
running binary, refreshes `binaries/ssg`, and relaunches
(`update.go:796-812`, `update.go:860-908`). The swap on a real install is not
verified in this document. Known gap: the staging call discards the verify
reason (`update.go`), so no log line names the failure.

### Windows process management

`internal/daemon/spawn_windows.go` — Job Object assignment is fully
implemented (CreateJobObject + SetInformationJobObject + AssignProcessToJobObject).
What is missing: the GUI-subsystem guard (verifying that `binaries/ssg.exe`
is the `ssg-hookw-win32-x64.exe` build, not the console-subsystem binary).
Add this check to `daemon.Start()` before spawning.

### Windows deep-link registry

the Electrobun `deep-link` module `ensureRegistered()` writes four registry values under
`HKCU\Software\Classes\sigmashake`. Not yet ported to Go. Use
`golang.org/x/sys/windows/registry` to replicate.

### File association registration

the Electrobun `file-association` module:
- Linux: writes `~/.local/share/mime/packages/sigmashake-rules.xml` then runs
  `update-mime-database`. Not yet ported.
- macOS: no-op at runtime (declared in Info.plist at build time). No action needed.
- Windows: four `HKCU\Software\Classes\.rules` registry values. Not yet ported.

### macOS dock badge

Polls `GET /api/json/pending` every 30s via `NSApp.dockTile.badgeLabel`.
Requires CGo or a helper binary to call the Objective-C API. Not yet implemented.

### macOS application menu

The full Application Menu (SigmaShake Desktop / File / Edit / View / Window / Help)
is defined in `internal/tray/tray.go` as a data structure but not yet wired to
`runtime.MenuSetApplicationMenu`. This requires constructing a Wails `*menu.Menu`
and calling `runtime.MenuSetApplicationMenu(ctx, m)`.

### Multi-window support

Wails v2 primary-window-only model: the setup, wizard, and dashboard share the
primary Wails window (via `runtime.WindowLoadURL`). True multi-window support
requires either Wails v3 (which has first-class multi-window) or creating
additional native windows via separate `wails.Run` goroutines (experimental).
The current implementation is single-window with navigation.

### Single-instance lock

`daemon.AcquireSingleInstanceLock()` takes an exclusive `flock(2)` on
`~/.sigmashake/desktop.lock` (`internal/daemon/singleinstance_unix.go`).
The kernel releases the lock when the process exits, so no PID-reuse check is
needed. If `flock` fails for any reason other than "already locked", the app
logs the error and starts anyway (`singleinstance_unix.go:48-51`).

### MAS Login Item (SMAppService)

The Swift helper binary (`Contents/MacOS/SigmaShakeDesktopLoginHelper`) that
calls `SMAppService.agent(plistName:).register()` must be compiled and staged
into the Wails MAS bundle. See the spec §4 and `darwin_mas_postwrap.ts` for
the exact plist and binary layout.

### Autostart plist content (macOS)

The exact plist written by `autostart.ts` for non-MAS macOS was not in the
read source files. `daemon/autostart.go` contains a best-effort reconstruction.
Verify against the Electrobun `autostart` module before shipping.

### Update poll foreground mode (15-min interval)

The spec says: 4h background poll, 15-min when dashboard window is open.
Currently only the 4h ticker is implemented. To add the 15-min foreground mode,
listen for Wails window focus/blur events and swap the ticker interval.

### wyhash bundle identity

The update manifest's `hash` field is `Bun.hash.wyhash(archiveBytes, 43770n).toString(36)`.
The Go port does NOT recompute this hash — it treats the hash as an opaque
string. The version-comparison approach (is `manifest.version > currentVersion?`)
is used instead for the `updateAvailable` check. This is correct for verification-only
use; if the Go port needs to GENERATE update.json, it must reimplement wyhash
with seed 43770 and Bun.Archive tar serialization.

## low-load build discipline

A full `wails build` is a heavy compile. Run it on an idle machine.

The build script does not read power or GPU state by default. A maintainer workstation that must check its power cap before a build can set `SSG_DESKTOP_POWER_GATE=1`. The gate then refuses to build when the cap cannot be read or is too high, and when a stream or a GPU job is running.

Safe build procedure:
1. Run `go mod tidy` on an idle machine to resolve deps.
2. Run `wails build` on an idle machine (Windows, macOS and Linux separately per target).

## First build steps (on an idle box)

```sh
cd sigmashake-desktop-linux

# 1. Resolve dependencies (adds wails/v2, golang.org/x/sys, etc. to go.mod).
#    Do NOT run this during a live stream.
go mod tidy

# 2. Generate Wails JS bindings for the App struct methods.
wails generate module

# 3. Build for the current platform.
wails build -o SigmaShakeDesktop

# 4. Or build with low-load parallelism (limits go's build parallelism).
GOMAXPROCS=4 wails build -o SigmaShakeDesktop
```

## Uninstall (Linux)

The release bundle carries `uninstall.sh`. The one-line installer puts it at
`~/.local/share/SigmaShakeDesktop/uninstall.sh`. The source is
`scripts/uninstall-linux.sh`. It needs no sudo.

```sh
~/.local/share/SigmaShakeDesktop/uninstall.sh --dry-run   # print the plan, change nothing
~/.local/share/SigmaShakeDesktop/uninstall.sh             # remove the app and the data that only the app owns
~/.local/share/SigmaShakeDesktop/uninstall.sh --purge-data  # also run `ssg uninstall --yes`
```

The default run removes the install directory (only when it holds the installer
marker), the `~/.local/bin/sigmashake-desktop` link, the launcher and autostart
entries, the `.rules` MIME type, the icon, a user systemd unit only if the file
exists (`scripts/uninstall-linux.sh:111-120`; the app writes none), and the
`desktop-update-state`, `desktop-legacy-backup` and `desktop-runtime-evidence`
folders of `~/.sigmashake`. `--purge-data` also removes the whole `~/.sigmashake`
folder and the hooks that ssg wrote into AI host configs. It does this through
the bundled `ssg uninstall --yes`. If that call fails, the app files stay. Quit
the app from the tray first: the script does not stop a running app.

Test: `go test -count=1 ./test/regression/ -run TestUninstallLinux` (scratch
HOME, stub engine). Bundles built before this script existed have no
`uninstall.sh`: use the manual steps in the IT review packet instead.

## Module path

`github.com/sigmashakeinc/ssg-desktop`

The GitHub org slug `sigmashakeinc/` is a URL identifier under a pending rename
— do not rewrite it as part of routine edits.
