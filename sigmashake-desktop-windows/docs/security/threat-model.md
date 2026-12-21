# sigmashake-desktop-windows — Threat Model

Last fully reviewed 2026-06-05. Surface C amended 2026-06-11 (updater digest
gate now fails closed; Authenticode role restated as a publish-lane control). File:line cites re-checked 2026-10-27
(W4-DRIFT-W, after the wave-4 code changes).

> **Status of the wave-4 Windows code: NOT RUN.** The serve ownership proof, the port revoke, the window that
> leaves the origin, the adopted-serve watch, the log redaction rules and the child-output reader are
> described below from reading the code. They have not been built or tested on Windows, because the Windows peers
> were offline. This code waits for a peer run. The last Windows peer runs are W4-F266W (full suite 2388 of 2388
> passed, Release build 0 errors) and one W4-F288 test; both came before these changes and are not evidence for the
> current tree.

STRIDE analysis of the native Windows desktop wrapper (C# / .NET 8 WinForms +
WebView2) that supervises `ssg daemon` + `ssg serve` and renders the SSG
governance dashboard. This document is consistent with `../../.security.toml`
(the control map — OWASP Web A01–A10, MITRE ATT&CK TA0001–TA0043, D3FEND) and
cites the same C# control references. It is the D3FEND `D3_MODEL` artifact.

## Scope and trust boundaries

The app is a **local, single-user desktop supervisor**. It has **no public or
network listener** — nothing binds to a routable interface. The only inbound
channels are loopback (`127.0.0.1` dashboard HTTP, consumed by the embedded
WebView2) and a **local-machine-only named pipe** (`\\.\pipe\sigmashake-desktop`,
argv forward for single-instance). The only outbound channels are loopback to the
local `ssg` daemon and an **HTTPS update check** to `github.com`.

Trust boundaries:

1. **Native host ⇄ child `ssg` processes** — the WinForms supervisor spawns and
   reaps `ssg daemon` / `ssg serve`; both run as the **same user** (no elevation).
2. **WebView2 renderer ⇄ native host** — the Chromium sandbox process talks to the
   host only over (a) the loopback dashboard HTTP it navigates to and (b) the
   WebView2 web-message RPC bridge (setup/wizard views only).
3. **Local user ⇄ HKCU persistence** — autostart Run key, `sigmashake://`
   protocol, and `.rules` association all live under **HKCU** (the user's own
   hive; any local user with that profile can already write it).
4. **App ⇄ update CDN** — outbound HTTPS to a hardcoded host; the downloaded
   installer is the only externally-sourced executable, gated by SHA-256.

Adversary model: a **local unprivileged process or user** on the same machine
(the primary realistic adversary for a localhost desktop app), and a
**network adversary** on the path to the update CDN (MITM). There is no remote
attacker surface because there is no remote surface.

Assets to protect: the `dashboard.token` bearer (grants dashboard/daemon API
access on loopback), the integrity of the spawned `ssg` cohort, the HKCU
persistence entries, and the integrity of the downloaded updater installer.

---

## Surface A — Native host (WinForms supervisor)

Lifecycle owner: `Program.cs` (STAThread entry, single-instance gate, exception
sinks) + `DesktopApp.cs` (orchestrator). Daemon supervision:
`Daemon/DaemonManager.cs` (scan/adopt/reap/spawn/stop), `Daemon/ProcQuery.cs`
(WMI `Win32_Process` liveness + PID-reuse guard), `Daemon/JobObject.cs`
(kill-on-close Job Object, cleared by the opt-in keep-sessions setting). Single-instance: `Integration/SingleInstance.cs`.
Persistence: `Integration/Autostart.cs`, `Integration/DeepLink.cs`,
`Integration/FileAssociation.cs`.

**Assets.** The supervised `ssg` process cohort, the single-instance lock, the
named-pipe argv channel, and the HKCU persistence registrations.

| STRIDE | Threat | Mitigation |
|---|---|---|
| **S**poofing | A local process connects to the named pipe `\\.\pipe\sigmashake-desktop` and feeds a forged `sigmashake://` / file-open argv to drive the running instance. | The pipe is **local-machine only** (no network transport, ATT&CK TA0008 `partial`). The host only routes recognized argv shapes — `.rules` paths route to `/plugins/workspace/?openFile=<enc>` and bare `sigmashake://` to the dashboard (`DesktopApp` open-url/file-open routing); the payload is treated as an *intent to open*, not a command, so a forged client can at most request the dashboard navigate to a deep link the user could already trigger. The single-instance owner identity is itself confirmed via cmdline (`SingleInstance.IsSigmaShakeDesktopCmdline`, looks for `com.sigmashake.desktop`) before yielding. **Updated 2026-10-25:** the pipe is now current-user-only on both ends (`Integration/ArgvPipe.cs:16-25`, `PipeOptions.CurrentUserOnly`: another account cannot connect, and a second launch refuses a pipe that another user owns, so a squatter cannot receive an activate link), a delivery is capped at 64 KiB with a 5 s read deadline (`ArgvPipe.cs:27`, `:103-113`) and only a JSON array of 1..64 strings is accepted (`ArgvPipe.cs:50`); ATT&CK TA0008 is `partial` in `.security.toml` (the earlier `na` here predates the pipe hardening; the residual is that another process of the same user can still reach the pipe). Tests: `test/SigmaShake.Desktop.Tests/SecurityControlsTests.cs:436-600`. |
| **S**poofing | A stale `desktop.lock` whose recorded PID was recycled to an unrelated process causes the real owner to be mis-identified (false "already running"). | `SingleInstance.Acquire()` uses exclusive create (`O_EXCL` semantics) **plus a PID-reuse guard**: it verifies the live lock holder is actually a SigmaShake Desktop process (`IsSigmaShakeDesktopCmdline`) before yielding (`.security.toml` TA0005, SingleInstance.cs:22-31). A recycled-PID lock no longer blocks a fresh launch; operator remedy is to delete the stale lock (RUNBOOK "single-instance lock contention"). |
| **T**ampering | A local user edits the HKCU autostart Run key / `sigmashake://` protocol command / `.rules` association to point the verb at a malicious executable. | These keys live in the **user's own HKCU hive** (`Autostart.cs` → `HKCU\...\Run`, `DeepLink.cs` → `HKCU\Software\Classes\sigmashake`, `FileAssociation.cs` → HKCU classes). A user who can write their own HKCU can already run arbitrary code as themselves — this is not a privilege boundary the app can or should defend. The app writes **HKCU-only, never HKLM** (no elevation, ATT&CK TA0004 `implemented`), so it cannot be abused to tamper with *other* users' or system-wide registrations. The autostart `<exe>` is always `Environment.ProcessPath` (the desktop exe), written via the typed `Microsoft.Win32.Registry` API, not `reg.exe` string interpolation. All three are user-visible and removable (tray toggle / Windows Settings > Startup Apps). |
| **T**ampering | A malicious actor swaps the resolved `ssg.exe` so the supervisor spawns a hostile binary. | `Core/SsgPath.cs ResolveSsgBinary()` resolves from **controlled locations in a fixed order** (`%SSG_BIN%` → bundled `BaseDirectory\binaries\ssg.exe` → `~/.sigmashake/bin/ssg.exe` → PATH) and `ProcessRunner.Spawn` uses an **explicit argument array** (no shell, no string interpolation — ATT&CK TA0002, A03). Before the daemon starts, `Core/AuthenticodeVerifier.CheckBundledSsg` verifies the Authenticode signature of the bundled `ssg.exe` with `WinVerifyTrust` when the shell itself carries a valid signature (a signed release). A bundled binary that fails is not started. Residual: an unsigned development build, and a binary chosen with `%SSG_BIN%`, the user cache or PATH, are outside this check by design. Tracked below in the findings tracker. The check (`DesktopApp.cs:338-349` `ResolveVerifiedSsg`) and the spawn are two separate steps and no handle is held across them, so a file that is swapped between them is not caught (time of check to time of use; open gap). |
| **S**poofing | A local process binds a port in 5599-5603 (before the serve does, or after it dies) and answers `/api/health` with a plausible version and pid, so that the shell adopts it, signals an unrelated pid, or sends it the dashboard token. | **Serve ownership proof** (`Daemon/ServeProof.cs`; code read, NOT RUN on Windows). The port scan sends no token (`DaemonManager.cs:286-318` `ProbeServeAsync`). The shell adopts a listener only after `AdoptRefusal` (`ServeProof.cs:70-84`): the claimed pid is above 1 and is not the shell; its start time is readable and stays the same during the proof (1500 ms tolerance, `Refusal` `:48-68`); it holds a listening TCP socket on the port in the loopback rows of the OS owner table (`GetExtendedTcpTable`: `ListeningPids` `:217-223`, `ParseTable` `:241-261`, loopback rows only `:225-239`); its command line is an ssg serve (`IsSsgServeCmdline` `:22-46`); it agrees with the record of this shell (`OwnedProcessRecord.Contradicts`); its executable is the ssg file that the shell runs (`QueryImagePath` `:144-159`, `SamePath` `:93-103`); and that file passes the Authenticode gate (`:90-91`). A refused listener is not adopted and not signalled, and the shell starts its own serve on a free port (`ScanPortsAsync` `DaemonManager.cs:547-581`, `RefusesAdopt` `:583-593`). The reap ends only the serve that `servd.pid` names, after the proof, on a process handle that stays open for the proof and the kill (`ReapStaleCohort` `:595-662`, `KillServeIfProven` `:695-702`, `Daemon/KillHandle.cs:41-60`); a claim that fails the proof costs nothing, and `servd.pid` and the eval daemon stay (`:629-633`). A serve that the shell spawned must hold its port before the shell uses it (`ServeProof.SpawnedServeOwnsPortAsync` `:173-183`; `DaemonManager.cs:1014-1078`: the check at 1016-1022, the end of the child and the failed start at 1023-1078), else the child is ended and the start fails. A port that a foreign process takes later is **revoked** (`DaemonManager.RevokeActivePort` `:149-155`, called at `:206`, `:1612`, `:1660`, `:1868`): `LiveDashboardPort.Revoke` (`Core/LiveDashboardPort.cs:29-34`) clears the live port, and every resolver refuses it, also from the handles of the last start (`TryResolve` `:40-52`, `Resolve` `:54-58`), so no poller, navigation or reload sends it the token (`Core/DashboardOriginPolicy.cs:29-30` `MayCarryToken`, `:32-47` `DecideReload`; `Ui/DashboardWindow.cs:202-238`, ``). An open dashboard window leaves the revoked origin at once for `about:blank` (`DaemonManager.PortRevoked` `:233`; `DesktopApp.cs:82-83`, `:917-928`; `Core/PortRevokeReactor.cs:19-29`; `Ui/DashboardWindow.cs:198-249`). A health tick watches an adopted serve every 10 s and revokes its port when the pid is gone, was reused, or no longer holds the socket (`TickAdoptedServe` `:175-207`, called at `:1410`; interval `:123`). A serve under another elevation, whose command line cannot be read, is refused (fail closed). **Gaps, stated plainly:** (a) the proof is a check at one moment; a re-proof of the listener at every request exists only on the Mac MAS lane, so a process that takes a proven port between two checks is found at the next tick or respawn, not at the request; (b) a dashboard page that is already loaded keeps calling its own origin until that tick or respawn finds the problem; (c) the eval daemon of a stale cohort is ended by the pid in its pid file after the liveness check, not after the serve proof (`DaemonManager.cs:639-652`); (d) this code has **not run on Windows** (see the status note at the top). |
| **R**epudiation | A lifecycle action (spawn, reap, update apply, single-instance yield) happens with no record. | Every lifecycle event sinks to the **daily rotating UTC log** `~/.sigmashake/desktop.YYYY-MM-DD.log` (`Core/Logging.cs`, append-only, `[<ISO-8601 UTC>] <message>`). `AppDomain.CurrentDomain.UnhandledException` + `TaskScheduler.UnobservedTaskException` both sink there (`Program.cs:64-69`). Gap (accepted for a local client): no remote/SIEM forwarding and no structured anomaly detection (`.security.toml` A09 / D3_DETECT `partial`). |
| **I**nfo disclosure | The dashboard bearer token leaks via a log line, crash dump, or environment. | The token is **never logged** (ATT&CK TA0006); it lives only in `~/.sigmashake/dashboard.token` (local file — no registry, no env var) and is read mtime-cached with no persistent in-memory copy across daemon restarts (`Core/TokenReader.cs`). See also Surface B for how it is appended to navigation. Every log line goes through one redaction function (`Core/Logging.cs` `Redact`; `LogWith` calls it before `AppendRecord` appends the line), whose rule set is the code of that method (the five patterns, the credential word list and the stages in `ApplyStage`). It splits a message at the newline, drops one trailing CR, cuts each line to 8192 bytes (`CapLine`), and runs five linear NonBacktracking patterns in this order: `Bearer <credential>`, name=value pairs with one of 27 credential words, JSON members of the same names, a name ':' value form (`ColonPattern`), and a bare JWT. The credential words are explicit case classes with no case flag (`FoldWord`). It fails closed: a line whose pattern exceeds 100 ms (`RedactTimeout`) is withheld, and if a pattern cannot be built, every non-empty line becomes a fixed "redaction unavailable" text (the static constructor and `TryBuildMatchers`). The output of the `ssg` children goes through the same function (`DaemonManager.PipeChildOutput` ``; the stderr tail that reaches the setup window text is redacted at ``). The child-output reader keeps at most 8193 bytes of a line, splits at the newline, drops one trailing CR and an empty line, and decodes UTF-8 with replacement (`DaemonManager.cs:1924-1994`). **Gaps that the code still has** (read from `Core/Logging.cs`; the older gaps G1 to G5 are closed in the code by the rules of `ApplyStage` and the patterns, and `F303RedactionTests.cs` rows 63 to 96 pin them): (a) an unquoted value with a space keeps the words after the first one, unless the name holds `password`, `passwd`, `pwd`, `secret` or `credential` (`IsPasswordClass`; `token=a b` masks only `a`); (b) `Authorization=Basic <value>` masks one word after `Basic` (`ApplyStage`, G2b); (c) a quoted value or JSON string that is open at the end of a line masks at most the next 64 lines (`MaxCarryLines`); (d) the `name: value` form (`ColonPattern`) needs the credential word to be a whole segment of the name, split at `-` and `_`, so a camel-case name such as `signInWithToken:` is not masked (a test pins this on purpose); (e) a name that has none of the 27 credential words is not masked. The patterns and the reader have **not run on Windows** (see the status note at the top). |
| **D**oS | A wedged or PID-reused stale `ssg` cohort prevents the daemon from coming up, hanging startup indefinitely. | `DaemonManager` reaps stale PIDs, dead entries, and PID-reused holders automatically via `ProcQuery` using `Win32_Process.CreationDate` (reads across the elevation boundary; `PidFileHolderReused` detects a holder that started *after* the pidfile mtime). `WaitForPortAsync` is bounded (default 60 × 200 ms ≈ 12 s, `Daemon/PortProbe.cs:37-46`; the shell's cold-start spawn budget is 150 × 200 ms ≈ 30 s, `Daemon/DaemonManager.cs:27`) and accepts HTTP 200 **or 401** as "up". The one unrecoverable case (a live `ssg` under a token the desktop cannot signal — e.g. left elevated) surfaces a `StaleUnreapableException` with a copy-pasteable operator diagnostic rather than spinning silently (RUNBOOK "stale process — reap blocked by elevation mismatch"). A live serve is ended only after the serve ownership proof (see the row on a forged serve). |
| **D**oS | The default dashboard port range is exhausted, so `ssg serve` never binds. | `Daemon/PortProbe.cs` walks `DefaultPorts` 5599–5603 and uses `IsPortBindableAsync` / `FindFreePortAsync`; failure is logged and surfaced (RUNBOOK "dashboard port conflict") rather than retried unbounded. |
| **E**oP | A child `ssg` process is orphaned and keeps running (or is hijacked) after the supervisor exits or crashes. | **Default (the setting "Keep Terminal Sessions After Quit" is off): every `ssg` child dies with the shell.** `DaemonManager.BindChild` (`Daemon/DaemonManager.cs:1104-1122`, final line `:1121`) puts each spawned child in a **kill-on-close Job Object** (`Daemon/JobObject.cs SuperviseChild:225-238` → `AssignPid:178-194`; the job comes from `EnsureJob:118-137` → `CreateJob(kill: true):94-101` → `SetLimit:159-175` with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`; the handle is never closed, `JobObject.cs:69-69`). When the supervisor process ends (clean exit *or* crash), the OS closes the handle and reaps the job (ATT&CK TA0040, D3_EVICT `partial`). `DaemonManager.Shutdown` (``) also ends the children explicitly through `Stop` (`:1263-1295`). **Opt-in (the user turns the setting on; Windows direct lane only): the named children stay running after the shell ends, by the user's choice.** `BindChild` then starts the `ssg serve` and `ssg daemon` children **outside** the Job Object (`:1116-1120`: `BindChild` returns before the `SuperviseChild` call at `:1121`) and records each child as `pid:startMs` in `desktop-prefs.json` (`RecordOwned` at `:1112`, which runs in both modes; `Daemon/OwnedProcessRecord.cs`, `Integration/Autostart.cs:47-51`). `ApplyKeepSessions` (`:1124`) and `Detach` (`:137`) call `JobObject.SetKillOnClose(false)` (`JobObject.cs:137-144` → `SetLimit(job, false):103-119`, `LimitFlags = 0`), so a child that is already in the job also survives. `Shutdown` then signals no process (`:1234-1240`). With the setting on, a crash of the shell also leaves the children running: no OS-level kill applies. These controls still apply with the setting on: (a) a kept child is taken over only on proof of pid and process start time (`TakeOver` `:1169-1204`, `OwnedProof`), never by pid alone, and a second proof runs before any signal (`EndTakenOver` `:1206-1232`); (b) tray "Quit and Stop SSG", update and rollback always end the children that the record proves as ours (`Integration/KeepSessions.cs:17-18`; `Shutdown` `:1297` and `StopOwnedAsync` `:1297-1304` call `TakeOverRecorded(force)` first; the callers are `DesktopApp.cs:1381` update, `:1406-1421` quit-and-stop, `:1452` rollback, `:1485` Shutdown); a serve that this shell only adopted, with no proof, is left alone (`Stop` `:1268-1268` and `:1284`, `StopOwnedAsync` `:1410`); (c) turning the setting off applies at once and re-arms the limit (`ApplyKeepSessions` `:1124`); (d) the children are spawned without `SSG_INSTALL_TOKEN` and `SSG_AUTH_TOKEN` (`ScrubTokens` `:1090-1098`); (e) the Microsoft Store (MSIX) lane has no setting and never keeps (`KeepSessions.cs:7`, `:13`). Residual, stated plainly: a kept child that sits in the job of an earlier session cannot join the job of a later session, so a later quit still ends it but a crash of that later session does not (`DaemonManager.cs:1145-1148`, `:1195-1198`, `JobObject.cs:5-5`); a kept `ssg serve` keeps listening on loopback behind the dashboard token while the shell is gone; and, as an inference not backed by a cite (no code or test names it; from the slice report), a daemon handed off to a new pid has no record and is not taken over. Not proven here: a real `ssg` surviving the closed stdout and stderr pipes after a quit. |
| **E**oP | The app is abused to gain elevated privileges on the host. | The process is a `WinExe` that runs **as the current user with no UAC elevation requested**; **all registry writes are HKCU-only** (no HKLM, no system writes); the Job Object is created without elevated privileges (ATT&CK TA0004 `implemented`, `.security.toml` D3_HARDEN). The app declares `PerMonitorV2` DPI + UTF-8 in `app.manifest` and requests no privileged manifest level. |

---

## Surface B — WEB_HTTP (WebView2 → loopback dashboard + virtual-host views + RPC bridge)

The main dashboard window navigates a WebView2 to `http://127.0.0.1:<port>?token=...`
(`Ui/DashboardWindow.cs`); the setup splash and first-run wizard are **local web
views served from a virtual-host mapping** (`Ui/SetupWindow.cs`, `Ui/WizardWindow.cs`,
`Ui/WebHost.cs`), not `file://` and not a network origin. The views talk to the host
over WebView2 web-message RPC (`Ui/ViewBridge.cs`, `Rpc/SetupRpcHandler.cs`,
`Rpc/WizardRpcHandler.cs`). Token gating: `Core/DashboardToken.cs WithDashboardToken`
appends `?token=` / `&token=`; `Core/TokenReader.cs` reads it mtime-cached;
`X-SigmaShake-Token` accompanies daemon API calls (`Update/Updater.cs:443`).

**Assets.** The `dashboard.token` bearer, the integrity of what the WebView2 is
allowed to load/execute, and the RPC method surface exposed to the setup/wizard pages.

| STRIDE | Threat | Mitigation |
|---|---|---|
| **S**poofing | A page impersonates the dashboard origin to harvest the token, or a foreign origin is loaded into the WebView2. | The dashboard origin is **hardcoded to `http://127.0.0.1:<resolved-port>`** with **no user input in host or port** (A10 SSRF `partial` — host/port are not user-controlled). Setup/wizard content is served only from `CoreWebView2.SetVirtualHostNameToFolderMapping("app.sigmashake.local", AppContext.BaseDirectory, Allow)` — the virtual host is **scoped to the app base directory** with an `Allow` ACL, so the pages load only bundled `views/` + `assets/`, never a remote fetch (A08 `implemented`). The navigation lock also lets a window go to `about:blank` (`UrlPolicy.IsBlankPage`, `Core/UrlPolicy.cs:12-13`; `Ui/DesktopWindow.cs:306`): the shell uses that page to move a window off a revoked origin, and it has no origin that a foreign process could serve. |
| **S**poofing | Another local process reads `dashboard.token` from disk and replays it against the loopback daemon. | The token is a **bearer for the loopback-only endpoint**. It does **not** rotate when `ssg serve` restarts: the serve loads the persistent file `~/.sigmashake/dashboard.token` and reuses its value (`sigmashake-gov/go/internal/server/server.go:808-834`, `loadDashboardToken`, priority 4; `:836-839` `loadOrGenerateToken`; it makes a new token only when the file is missing or unreadable, or the token is older than 30 days, `sigmashake-gov/go/internal/config/dashtoken.go:203`, the age check in `usable`, which `LoadOrGenerate` at `:172` calls; limit `DashTokenMaxAgeMs` at `:20`). A process that gets the token can therefore use it against the next serve too, until that expiry. The shell sends it only to a port that it proved (adopt proof and spawn owner proof, `Daemon/ServeProof.cs`; see the row on a forged serve in Surface A) and revokes a port that a foreign process holds (`Core/LiveDashboardPort.cs:29-34`). The proof is a check at one moment (a re-proof at every request exists only on the Mac MAS lane), and a loaded page keeps calling its own origin until the shell finds the problem and moves the window to `about:blank` (`Ui/DashboardWindow.cs:198-249`). It is not reusable from any remote network because nothing listens off-loopback. A local process that can read `~/.sigmashake/dashboard.token` already has the user's file access (and thus local code execution as that user) — at which point the token is not the weakest link. This is the same accepted local-adversary boundary as Surface A. |
| **T**ampering | A loaded page navigates the WebView2 to a malicious URL, or script injects into the renderer. | In **release builds**, `CoreWebView2.Settings.AreDevToolsEnabled = false` and `AreDefaultContextMenusEnabled = true` (`Ui/WebHost.cs` `ReleaseModeSettings`, applied at `:130`; A05 / TA0005 / D3_HARDEN): the DevTools are off, and the default context menu stays on for Copy/Paste, with no "Inspect" entry because DevTools are off (`:92-92`). In every window and every build, autofill and password save are off (`Ui/WebHost.cs:95` `BrowserHardeningSettings`, applied by `:98` `ApplyBrowserHardening` from `Ui/DesktopWindow.cs:214`). The inspector follows `Core/DevToolsPolicy.cs:7-15` (applied by `Ui/WebHost.cs:80-90`): on only for a `-dev` version or `SSG_DESKTOP_DEVTOOLS=1`, and never in a Store (MSIX) package. The WebView2 Chromium **renderer runs in its own sandboxed process** (D3_ISOLATE). The user-data folder is isolated to `~/.sigmashake/webview2`. The dashboard SPA itself is served by `ssg serve` (governed by `sigmashake-gov`); this host does not re-bundle or inject script into it. |
| **R**epudiation | An RPC-driven action (e.g. wizard runs `ssg init`, toggles autostart) leaves no trace. | RPC handlers shell `ssg` via `Rpc/SsgCli.cs` / `ProcessRunner`, whose spawns and outcomes are logged to the daily UTC log; setup/wizard state transitions persist to `wizard.json` (atomic temp+rename, `Integration/WizardState.cs`). `ssg`-side governance actions are independently recorded by the daemon's own audit trail. |
| **I**nfo disclosure | The RPC bridge or a push message leaks host internals or sensitive state to the page. | The bridge accepts **v1 request envelopes** only (a string web message). The generated `SsfwDispatcher` checks the window grant, origin, license, params and result before it dispatches to a **typed, registered method set** (`ViewBridge.Register(...)`; `SetupRpcHandler` / `WizardRpcHandler`). Host events leave through the generated `SsfwEventEmitter` (`Rpc/SsfwEvents.cs`), which checks the payload and the grant of the window; there is no eval and no arbitrary host-object exposure. The DTOs expose **only setup/wizard state** (`Rpc/Dtos.cs` — `SetupStatus`, `WizardStateDto`, `AgentMetaDto`, hub/plan DTOs; ATT&CK TA0009 `partial`). Serialization uses `DefaultIgnoreCondition = WhenWritingNull` so unset fields aren't emitted. The token is appended to navigation by the host, not handed to page script via RPC. |
| **D**oS | A page floods the RPC bridge or hangs a request to wedge the setup/wizard UI. | The bridge is request/response with per-call ids; the view-side generated module applies a `maxRequestTime` timeout (rejects on elapse), so a non-responding handler cannot hang the page indefinitely. The bridge surface is reachable only from the two **locally-served** views, not from any network origin. **Updated 2026-10-25:** the host side is bounded too: a request over the 256 KiB cap of the setup and wizard channel is dropped before parse (`Rpc/RpcAdmission.cs:25` `AdmitText`, asked at `Ui/ViewBridge.cs:111`; cap `Rpc/RpcLimits.cs:5`) and a 40-burst / 20-per-second token bucket drops a flood before any handler runs (`Rpc/RpcAdmission.cs:32`, `Rpc/RpcLimits.cs:9-11`). Only the dashboard channel keeps the 16 MiB + 64 KiB cap (`Rpc/RpcLimits.cs:7`, `Rpc/DashboardBridge.cs:109`), for the saveBlobDownload payload. **Updated 2026-10-26:** the origin gate (`Rpc/RpcAdmission.cs:14`, asked at `Ui/ViewBridge.cs:93`) and the size and rate decision are steps of the pure `RpcAdmission`, and the bridge dispatches only after them. Only an `Admitted` decision reaches the dispatcher (`Ui/ViewBridge.cs:120`), so a test fails if a step is removed (`RpcAdmissionTests.cs:99`, `MergeSecurityW3Tests.cs:75`). The same 256 KiB cap (`Rpc/RpcLimits.cs:5`) applies to the dashboard glass message. The former `RpcAdmission.Evaluate` path had no production caller and was deleted. The text of a foreign-origin message is never read, on all three channels (`MergeSecurityW3Tests.cs:31`, `:48`, `:67`). **Updated 2026-12-19:** the separate Store mas message channel is removed, and the Store purchase code is removed with it. `purchasePro` and `restore` have no handler, `getStoreState` always answers closed (`Rpc/DashboardBridge.cs`), and the shell injects no script into the dashboard (`StoreStateBridgeTests.cs`). Tests: `RpcAdmissionTests.cs:13-117`, `SecurityControlsTests.cs:602-662`, `SsfwViewBridgeTests.cs:91`. |
| **E**oP | An RPC method is abused to make the host do something outside the setup/wizard contract (e.g. arbitrary process exec, arbitrary file read). | Only an **allowlisted set of methods is registered** on the bridge (`retryStartup`, `openStartupLog`, `getStartupStatus`, `getAppInfo`, `listAgents`, `getInitPlan`, `runInstall`, auth/hub, `pickDirectory`, …); unregistered methods reject. The handlers map to **fixed, named operations** (shelling `ssg` with explicit arg arrays, opening today's log, a `FolderBrowserDialog` directory pick) — no method takes a free-form command line or shell string (A03 / ATT&CK TA0002 `partial`). `pickDirectory` returns a path chosen by the OS dialog, not by the page. |
| **E**oP | SSRF — a page coerces the host into making requests to an attacker-chosen address. | **Mitigated by design:** the only host-initiated HTTP destinations are the **hardcoded loopback dashboard** (`127.0.0.1:<resolved-port>`) and the **hardcoded update CDN** constant (`Update/Updater.cs` `LatestUrl`). No host or URL on either path comes from page/user input (A10 `partial`). The installer download URL is taken only from the CDN-served `latest.json`, never from the page. **Updated 2026-10-25:** that URL is now pinned in code to `https://github.com/sigmashakeinc/sigmashake/releases/...` (`Update/UpdateUrlPolicy.cs:9`, applied at `Update/Updater.cs:180` and `:239`), so even a signed manifest cannot redirect the download to another host; and a URL that a page or ssg output asks the host to open in the browser is allowlisted before any shell-execute (`Core/ExternalLauncher.cs:7`, `Rpc/SetupRpcHandler.cs:64`, `Rpc/SsgCli.cs:285`). Tests: `SecurityControlsTests.cs:69-434`, `UpdaterTests.cs:198`. |

---

## Surface C — Updater / supply chain

`Update/Updater.cs` polls `https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest.json`
(`{version,url,sha256,notes}`), and on a newer semver downloads the NSIS installer to
`%TEMP%\SigmaShakeDesktopUpdate\`, **verifies SHA-256 before launch** (fail-closed:
a pointer without a 64-hex `sha256` is refused and the download deleted), launches
it, and quits so it can replace files. The desktop exe and installer are
**Authenticode-signed** (Azure Artifact Signing, `build/sign-files.ts`). The
updater downloads a full installer. It does not apply a delta patch.

**Assets.** The integrity of the downloaded installer (it runs with the user's
privileges and replaces application files) and the contents of the update-notify POST.

| STRIDE | Threat | Mitigation |
|---|---|---|
| **S**poofing | A spoofed CDN or DNS hijack serves a fake `latest.json` / installer. | The CDN host is **hardcoded and reached only over HTTPS** (`LatestUrl` constant; A02 `partial`); TLS authenticates `github.com` and protects the channel. The installer URL is taken from the (HTTPS-fetched) `latest.json`, and the downloaded bytes are **SHA-256-verified against the `sha256` field before launch** — a swapped binary fails the digest and the apply aborts without quitting (RUNBOOK "updater latest.json fetch or signature failure"). |
| **T**ampering | A man-in-the-middle tampers with the installer in transit, or substitutes a malicious installer. | (1) HTTPS/TLS to the CDN; (2) **SHA-256 verification** of the downloaded installer against the pointer before launch (`Updater.cs ApplyPendingUpdateAsync`, A08 / ATT&CK TA0042) — the gate **fails closed**: a pointer with no 64-hex digest (or a digest mismatch) refuses the apply and deletes the download, so the SHA-256 digest is the **enforced** integrity line. (3) **Authenticode signing** of the installer and exe (OV cert via Azure Artifact Signing) is applied in the publish lane, and the updater verifies it with `WinVerifyTrust` (`AuthenticodeVerifier.IsInstallerTrusted`: Certificate Table, then the signature with a whole-chain revocation check; an unreachable revocation server does not refuse, because the SHA-256 and Ed25519 gates bind the file) and refuses an installer that fails. It is **not an OS-enforced launch gate** here: the updater's `HttpClient`→`FileStream` download writes no Mark-of-the-Web, so SmartScreen does not evaluate the file at `Process.Start`; the signature is surfaced only via the interactive NSIS installer UI / file properties and the publish-side signing checks. |
| **T**ampering | The bundled `ssg.exe` is replaced on disk and re-executed by the supervisor without re-verification. | **Mitigated for signed builds:** the C# host verifies the Authenticode signature of the bundled `ssg.exe` with `WinVerifyTrust` before the daemon starts (`AuthenticodeVerifier.CheckBundledSsg`, no revocation check, so an offline machine still starts). It applies when the shell exe is itself validly signed. Residual: a development build, and a binary that the user chose (`%SSG_BIN%`, user cache, PATH); and the check (`DesktopApp.cs:338-349`) and the spawn are two steps with no handle held across them, so a file that is swapped between them is not caught (time of check to time of use). Compensating controls: `ResolveSsgBinary` only resolves from controlled locations, and `ssg` is signed at publish. |
| **R**epudiation | An update apply (or a failed/aborted one) leaves no record. | The updater logs each check, the `no update (latest.json absent)` INERT case, SHA refusals (`updater: REFUSING TO APPLY — sha256 mismatch ...` / `updater: REFUSING TO APPLY — latest.json carries no sha256`), download failures, and the apply to the daily UTC log; toast notifications are deduped per `{hash, version}` via `Integration/UpdateState.cs`. |
| **I**nfo disclosure | The update-notify POST to the daemon leaks user or host data. | The notify POST to `/api/notify-desktop-update` (which drives the in-app SSE banner) sends **only `{hash, version}`** (`Updater.cs:433`, ATT&CK TA0010 `partial`) — no machine identifiers, no telemetry, no user data. The outbound update *check* to the CDN is a plain GET of `latest.json` and carries no user-data payload. |
| **D**oS | A malformed `latest.json`, a 404, or a download error wedges the app. | The updater **ships INERT and safe**: a 404 logs `no update (latest.json absent)` and returns; a missing/non-hex `sha256` **refuses the apply (fail closed)** — the download is deleted and the app keeps running; a digest mismatch likewise aborts **without quitting**; a `%TEMP%` write/TLS failure logs the exception and does not quit (ADR-0003; RUNBOOK). A single in-flight flag prevents re-entrant double-fire across the 5 s / 4 h / 15 min cadence. |
| **E**oP | A forced "downgrade" or a pre-release build is offered as an update to slip in an older, vulnerable version. | The version comparison is **semver `version > AppInfo.Version`** and **strips the pre-release suffix conservatively**, so `-rc` builds are never offered as updates (ADR-0003 step 2). An update is only ever applied after the SHA-256 gate, so a downgrade installer would still have to match a manifest the operator published. |

---

## Cross-cutting controls

These apply across all three surfaces (mirrors `.security.toml` D3_HARDEN /
D3_DETECT / D3_EVICT / TA0004 / TA0006):

- **No network listener, loopback-only.** Nothing binds to a routable interface
  (ATT&CK TA0001 `partial`, TA0043 `na`, D3_ISOLATE). The dashboard is `127.0.0.1`
  only; the named pipe is local-machine only; there is no health/version endpoint
  on any network interface (`--version` / `--status` write to stdout only).
- **HKCU-only persistence, no elevation.** All registry writes are HKCU
  (autostart Run, `sigmashake://`, `.rules`); the process never requests UAC
  elevation and never writes HKLM or system state (TA0004 `implemented`).
- **PID-reuse guards everywhere identity matters.** Both the single-instance lock
  (`SingleInstance.cs:22-31`) and the daemon reaper (`ProcQuery.cs`
  `PidFileHolderReused` / `CreationDate`) confirm process identity before acting,
  so a recycled PID never causes a wrong kill or a false block.
- **Job Object reaping.** By default, supervised `ssg` children are reaped on exit
  or crash via a kill-on-close Job Object (`JobObject.cs`; TA0040, D3_EVICT). If the user turns
  on "Keep Terminal Sessions After Quit", the named children stay after quit (see Surface A, EoP).
- **Token never logged; persistent across `serve` restarts.** `dashboard.token` lives only
  in a local file, is read mtime-cached, and never appears in logs, env, or the
  registry (TA0006). It is loopback-scoped. The serve reuses the file value on every start
  (`sigmashake-gov/go/internal/server/server.go:808-834`, `loadDashboardToken`), so it does
  not rotate on a restart; it makes a new token only when the file is missing or unreadable,
  or the token is older than 30 days (`:836-839`; the age check is `sigmashake-gov/go/internal/config/dashtoken.go:203`).
- **The token goes only to a proven port.** The shell adopts, signals and sends the token only
  after the serve ownership proof (`Daemon/ServeProof.cs`), revokes a port that a foreign process
  holds (`Core/LiveDashboardPort.cs:29-34`), moves an open dashboard window off a revoked origin,
  and watches an adopted serve (`DaemonManager.cs:175-207`). The full list is in Surface A, row
  "A local process binds a port in 5599-5603". This code has not run on Windows (see the status
  note at the top).
- **Daily rotating UTC log.** All lifecycle + exception events append to
  `~/.sigmashake/desktop.YYYY-MM-DD.log` (`Core/Logging.cs`), shared by convention
  with the BEAM supervisor.
- **Typed IPC and spawns, no shell.** Daemon IPC and the WebView2 RPC bridge use
  typed JSON DTOs; process spawns use explicit argument arrays via `ProcessRunner`
  — no shell interpolation anywhere (A03 / TA0002).
- **WebView2 hardening in release.** DevTools + default context menus disabled,
  renderer sandboxed, virtual host scoped to the app base directory (A05 / TA0005 /
  D3_HARDEN / D3_ISOLATE).

## Residual risk acceptance

- **Local-adversary file access.** Any process or user with read access to
  `~/.sigmashake/` already has local code execution as that user; at that point the
  `dashboard.token` and HKCU entries are not the weakest link, so application-layer
  encryption of local state is not pursued (rationale in
  `../privacy/encryption-at-rest.md`). Operators are encouraged to enable BitLocker
  full-disk encryption.
- **WebView2 Evergreen runtime** is updated by Microsoft outside this repo
  (`.security.toml` A06 note); the app inherits its patch cadence.
- **Wave-4 Windows code is unproven.** The serve ownership proof, the port revoke, the adopted-serve
  watch, the redaction rules and the child-output reader have no Windows build or test
  result for the current tree. The Windows peers were offline, so this code waits for a peer run.
- **The ownership proof is a check at one moment.** A re-proof of the listener at every request
  exists only on the Mac MAS lane. A process that takes a proven port between two checks is found at
  the next health tick or respawn, and a page that is already loaded keeps calling its own origin
  until then.
- **Time of check to time of use on `ssg.exe`.** The signature check of the bundled `ssg.exe`
  (`DesktopApp.cs:338-349`) and the spawn are two steps with no handle held across them.
- **Redaction limits.** The log redaction has the limits that the token-leak row of Surface A lists
  (an unquoted value with a space for a name that is not password-class, a quoted value that is open
  for more than 64 lines, a camel-case name in the `name: value` form, a name with no credential word).
  The rules are the code of `Core/Logging.cs` `Redact`.

## Findings tracker

Initial model — the two open items are **documented partials already tracked in
`../../.security.toml`**, not undocumented gaps:

| # | Finding | Surface | Severity | Status | Reference |
|---|---|---|---|---|---|
| 1 | The NuGet packages (`Microsoft.Web.WebView2`, `System.Management`, and the indirect `System.CodeDom`) were pinned in the csproj but not scanned. The publish lane now has a gate that stops on a High or Critical advisory and on a stale SBOM (`build/release.sh` supply-chain gate, rules in `scripts/sbom-check.ts`, tests in `tools/test/sbom-check.test.ts`). The gate has never run on the Windows publish host, and it runs at each publish, not on a timer. WebView2 Evergreen auto-updates via Microsoft outside the repo. | Supply chain (all) | Low | **Open — partial: gate in code (2026-10-28), not yet run on the Windows peer** | `.security.toml` A06 |
| 2 | The bundled `ssg.exe` is verified with `WinVerifyTrust` before spawn (`AuthenticodeVerifier.CheckBundledSsg`) only when the shell is itself validly signed. A development build, and a binary chosen with `%SSG_BIN%`, the user cache or PATH, are outside the check, and the check and the spawn are separate steps (time of check to time of use). | Native host / Updater (A, C) | Low | **Mitigated for signed builds — residual accepted** | `.security.toml` TA0042 + `[notes] TA0042`; RUNBOOK signing section |
| 3 | No structured anomaly detection or remote SIEM forwarding from the desktop client; detection is the local daily UTC log only. | Cross-cutting | Low | **Open — accepted/partial** | `.security.toml` A09 / D3_DETECT |
| — | No other numbered findings in the 2026-06-05 model. The open gaps that wave 4 adds are not numbered findings; they are stated in the residual-risk section above: the wave-4 Windows code has not run, the ownership proof is a check at one moment, and the redaction limits that the token-leak row of Surface A lists (the older gaps G1 to G5 are closed in `Core/Logging.cs`; `F303_G5_AQuotedValueThatSpansLinesMasksThePartOnTheNextLine` in `F303RedactionTests.cs` pins G5). | | | | |

## Review cadence

Re-review on any change to a daemon-supervision path (`Daemon/*`), the RPC bridge
or WebView2 settings (`Ui/WebHost.cs`, `Ui/ViewBridge.cs`, `Rpc/*`), the updater
(`Update/Updater.cs`), or the HKCU persistence (`Integration/*`) — and at minimum
within the 180-day freshness window the workspace cert scanner enforces on this
file. Keep this document consistent with the code it describes.
