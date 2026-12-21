# sigmashake-desktop-windows — SigmaShake Desktop (native Windows)

Native Windows desktop wrapper for the SSG governance dashboard, written in
**C# / .NET 8 WinForms + WebView2**. The dashboard you see is the localhost SPA
served by `ssg serve`, loaded straight into an embedded WebView2 — it is never
re-bundled. Only the setup splash and first-run wizard are local web views
(from `shared/desktop-views/`) bridged to the C# host over WebView2.

## Why a native rewrite

- **No Bun runtime.** One tray-resident `WinExe` process supervises the
  `ssg` cohort and hosts WebView2 — nothing self-extracts on first launch.
- **WebView2 Evergreen** is already present on Windows 11, so the bundle stays small
  and the rendering engine tracks the OS.
- **Faithful win32 port.** The control flow, retry/guard logic, log lines, and the
  RPC wire shape follow the native WinForms behavioral spec. Only the `win32`
  code paths are implemented; every macOS / Linux / Mac App Store branch is dropped.

## How the web-UI technique works

1. On launch the **setup splash** (`views/setup/`) opens in a WebView2 form and shows
   progress over the RPC bridge.
2. The host resolves `ssg`, then supervises it: it adopts an already-running
   same-version `ssg serve`, or spawns `ssg daemon` + `ssg serve --port <p>`
   (it binds 127.0.0.1; Go `ssg serve` has no `--host` flag) fresh, tying each child to a kill-on-close Windows Job Object.
3. Once a port answers (probe accepts HTTP 200 **or** 401 as "up"), the host either
   runs the **first-run wizard** (`views/wizard/`) or navigates the **dashboard
   window** to `http://127.0.0.1:<port>?token=...`.
4. The dashboard is the real `ssg serve` SPA. Closing its window does **not** quit the
   app — the tray menu owns lifecycle.

The dashboard is token-gated (auth on by default); the host appends `?token=` to the
first navigation, after which the SPA carries the token forward via cookie + CSRF
header. The token lives at `~/.sigmashake/dashboard.token`.

## Prerequisites

- **.NET 8 SDK** (`net8.0-windows10.0.19041.0`, min version `10.0.17763.0` — the
  Windows SDK projections supply `Windows.Services.Store` for the Store lane).
- **WebView2 Evergreen runtime** — preinstalled on Windows 11; otherwise install the
  Evergreen Bootstrapper from Microsoft.
- **An `ssg` binary**, resolved in this order (first existing file wins):
  1. `%SSG_BIN%` (explicit override)
  2. bundled `binaries\ssg-hookw.exe`, then `binaries\ssg.exe`, next to the published exe
  3. `~/.sigmashake/bin/ssg.exe`
  4. on PATH (`where ssg.exe`)

  Release installers include both bundled twins. For development, install the
  standalone CLI with `install.ps1` from
  `https://github.com/sigmashakeinc/sigmashake/releases/latest/download/install.ps1` or stage both
  artifacts next to the exe (see below).

## Build & run

```powershell
# from sigmashake-desktop-windows/
dotnet restore SigmaShakeDesktop.sln
dotnet build -c Release SigmaShakeDesktop.sln

# dev run — needs ssg on PATH or %SSG_BIN%
dotnet run --project src/SigmaShake.Desktop

# pure-logic unit tests (no WebView2, no live daemon)
dotnet test
```

Headless inspection (no window — for CI / health probes / AI tooling):

```powershell
SigmaShakeDesktop.exe --version    # JSON: name, version, platform, arch
SigmaShakeDesktop.exe --status     # JSON: sigmashakeHome, ssg binary path/exists, wizard state
```

## Publish

```powershell
pwsh build/publish.ps1
```

This runs `dotnet publish -c Release -r win-x64` twice — a **framework-dependent**
build and a **self-contained single-file** build — into `publish/`. The script then
echoes:

- the **ssg staging** step: copy both Windows builds into `binaries\`:
  **GUI-subsystem `ssg-hookw.exe`** for Desktop's internal daemon/workers and
  **console-subsystem `ssg.exe`** for terminals. The installer exposes only the
  console twin on User PATH; the resolver prefers hookw internally so no conhost
  windows flash.
- the **WebView2 dependency** note: end users need the Evergreen runtime; the
  self-contained single-file build bundles the .NET runtime but **not** WebView2.

> `binaries/`, `publish/`, and built `*.exe`/`*.dll`/`*.pdb` are git-ignored — never
> commit compiled binaries.

## Daemon supervisor + tray

The process is a tray-resident supervisor:

- **Tray** (`Ui/TrayController.cs` + `Ui/Menus.cs`): a `NotifyIcon` with a greyed
  version header, an "Open Dashboard / Open Workspace / Open Plugins / Reload Dashboard
  / First-run Wizard" block, a Start-at-Login toggle, "Send Feedback... / View Logs /
  SigmaShake.com / About...", and **Quit**. When an update is staged, an "Update vX
  ready - Restart to apply" row floats to the top. All labels are ASCII (`...`, `-`).
- **Supervisor** (`Daemon/DaemonManager.cs`): adopts a same-version `ssg serve` if one
  is up on ports 5599–5603; otherwise reaps version-mismatched or stale (dead /
  PID-reused / unsignalable) cohorts, spawns a fresh `ssg daemon` + `ssg serve`, and
  waits for the port. Each child is bound to a kill-on-close Job Object so a desktop
  crash can't orphan an `ssg.exe`.
- **Single instance**: a second launch forwards its argv (a `sigmashake://` deep link
  or a double-clicked `.rules` file) to the running instance over the named pipe
  `\\.\pipe\sigmashake-desktop` and exits — it never spawns a competing supervisor.

## Updater (bounded divergence)

The native updater is a **GitHub Releases installer checker**, not a delta-patch updater. It polls
`https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest.json`
(`{ version, url, sha256, notes, notice }`); on a newer semver it surfaces a tray row + a
deduped balloon and notifies the daemon (for the in-app SSE banner). "Restart to apply"
downloads the NSIS installer from GitHub Releases
(`https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v<ver>/<asset>`)
to `%TEMP%`, verifies SHA-256, launches it, and quits so it can replace files. The updater
follows at most five redirects and checks each hop (`github.com`,
`*.githubusercontent.com`, https only). The Ed25519 manifest signature stays. The updater is
**upgrade-only** — it acts only on a newer semver and never downgrades. Reverting to an
older build is therefore a manual reinstall; GitHub Releases (`desktop-windows-v<ver>`) is the
durable archive.

SigmaShake Desktop is open source (Apache-2.0) and free. See `LICENSE`. The app shows a
one-time notice about it (once per notice id): "SigmaShake is now open source (Apache-2.0)
and free. No license or subscription is needed."

## Files & state

The app shares `~/.sigmashake/` with the `ssg` binary it spawns and with the
local Elixir supervisor:

| Path | What |
|---|---|
| `desktop.YYYY-MM-DD.log` | append-only daily log (UTC-dated) |
| `wizard.json` | first-run wizard state (camelCase) |
| `dashboard.token` | dashboard auth token (read-only here) |
| `desktop.lock` | single-instance PID lock |
| `desktop-prefs.json` | autostart preference + first-run-notified flag |
| `desktop-update-state.json` | update-toast dedup |
| `desktop-window-state.json` | dashboard window frame |
| `servd.pid` | global `ssg serve` PID file |
| `run/<hash>/evald.{sock,pid}` | per-workspace daemon socket + PID |

See `RUNBOOK.md` for ops: stale-process recovery, single-instance/argv forwarding, the
updater `latest.json` contract, and signing/packaging follow-ups. See `ARCHITECTURE.md`
for the binding type/signature contract.

---

SigmaShake Desktop is published by SigmaShake.
