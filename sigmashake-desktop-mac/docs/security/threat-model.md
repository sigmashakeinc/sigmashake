# Threat Model — SigmaShake Desktop (macOS, native Swift/AppKit)

Last reviewed: 2026-11-13 (agent re-check of the claims and cites against the code that changed since 2026-10-28: plugin daemons, the ssfw-only dashboard channel, the default of the serve token gate, the rollback download guards; operator signature pending)
Owner: SigmaShake
Scope: the native macOS shell in `sigmashake-desktop-mac` only — the AppKit
application that supervises `ssg daemon` + `ssg serve` and hosts the governance
dashboard in a `WKWebView`. The governance engine (`ssg`) and the cloud estate
are threat-modeled in their own projects; this document covers the desktop
shell's trust boundaries and the seams between them.

This is a STRIDE model (Spoofing, Tampering, Repudiation, Information
disclosure, Denial of service, Elevation of privilege) applied per surface. It
describes the shipped design and its mitigations; it makes no compliance
certification claim (see `docs/customer/security-whitepaper.md` for the honest
posture summary).

## Trust boundaries / data-flow overview

```
[user] ──GUI──> AppKit shell ──spawns──> ssg daemon / ssg serve (child procs)
                   │                              │
                   │ loads (ssgview://)           │ binds 127.0.0.1:<port>
                   ▼                              ▼
            WKWebView (setup/wizard)      dashboard SPA (loopback HTTP)
                   │ ssfw channel                 ▲ token gate on or off
                   ▼                              │ (Surface 1)
            native RPC bridge ──argv──> ssg … --json
```

Processes run in three separate protection domains:
- the AppKit host (native Swift),
- the bundled `ssg` child (pure-Go, ICU-free; separate codesigned process; in
  the MAS lane it joins the sandbox container via `com.apple.security.inherit`),
- Apple's own pre-signed sandboxed WebContent/GPU helper that runs WKWebView's
  JavaScriptCore.

On the Developer ID lane the shell also runs two signed plugin daemons as
children (`sigmashake-vitals` and `openrigd`). Surface 4 covers them. The MAS
lane does not run them.

The host hosts **no in-process JS engine** and allocates **no JIT pages**, so
neither the Developer ID nor the MAS lane carries `allow-jit` /
`allow-unsigned-executable-memory` at the app level.

## Surface 1 — WKWebView (dashboard + setup/wizard views)

- Spoofing: the dashboard is loopback-only (`http://127.0.0.1:<port>`). A
  remote origin cannot reach the listener. **The token gate is off by default.**
  Since 2026-11-06, `ssg serve` on a loopback bind with
  no `~/.sigmashake/dashboard-auth.json` runs with the token gate off
  (`serveApplyAuthOff`, `sigmashake-gov/go/internal/cli/serve_cmd.go:718-734`;
  a missing file reads as "off", `:2155-2157`). The gate stays on when the file
  says on, when the file cannot be read or parsed (`:2158`, `:2164-2167`), when
  the bind is not loopback and no file exists (`:721`), and when a named
  operator exists (`:724-727`). The Desktop spawns `ssg serve --port N` and
  passes no bind or auth setting (`DaemonSupervisor.swift:1709-1711`). The
  Developer ID lane passes the environment of the app on (`SsgPath.swift:79-80`).
  No file in Sources writes `dashboard-auth.json`. So by default any local
  process, or other local user, that reaches the loopback port gets the
  dashboard API with no credential. The refusal of cross-site, state-changing
  browser requests remains (`sigmashake-gov/go/internal/server/router.go:314-320`, `authOffWriteRefused`; the notice text is `sigmashake-gov/go/internal/cli/serve_cmd.go:736-738`). This is an open gap of the
  default setup. With the gate off, `loadDashboardTokenWith` returns an empty
  token and never reaches the token store
  (`sigmashake-gov/go/internal/server/server.go:878-892`), so that serve does
  not write or renew `~/.sigmashake/dashboard.token`.
  With the gate on, the token (`?token=` + `X-SigmaShake-Token`, see
  `DashboardToken.swift`) does **not** change when `ssg serve` restarts. The
  serve keeps it in that file and reuses it until it is 30 days old, unless
  `SSG_DASHBOARD_TOKEN` is set (`loadDashboardToken`,
  `sigmashake-gov/go/internal/server/server.go:866-892`). The 30-day expiry is
  in the config token store, not in `loadOrGenerateToken`
  (`sigmashake-gov/go/internal/server/server.go:894-897`): the limit is
  `DashTokenMaxAgeMs` (`sigmashake-gov/go/internal/config/dashtoken.go:20`),
  checked in `usable` (`:203`), which `LoadOrGenerate` calls (`:172-191`). A
  token that reaches a wrong process stays valid after a restart. So the shell
  sends the token only to a port that it has proved (Surface 4, "Port ownership
  and the token").
- Spoofing (token in the shell): `DashboardToken.read` refuses an unsafe token
  file. If a group or other user can read `~/.sigmashake/dashboard.token`, the
  shell sets the mode to 0600, and if that fails it does not use the token
  (`tokenFileIsPrivate`, `DashboardToken.swift:21-33`, called at `:46-50`). It
  also refuses a token that is shorter than 32 or longer than 512 scalars, or
  that has a character outside `A-Za-z0-9-_.~` (`isWellFormed`,
  `DashboardToken.swift:12-19`, used at `:66-71`). Both checks guard the read of
  the shell only: the plugin daemons read the file themselves (Surface 4). The
  terminal session id of an SSE event is percent-encoded before it joins a
  dashboard URL, so it cannot add a query parameter or move the token
  (`navigateToTerminal`, `WindowManager.swift:310-314`).
- Spoofing (setup/wizard origin): setup/wizard assets load over the fixed-origin
  `ssgview://app/` custom scheme (`ViewSchemeHandler.swift`), not `file://`, so
  every view shares one controlled origin.
- Elevation (native channel of the dashboard): the dashboard webview has one
  channel to the host, `ssfw`, with the fixed window label `main`. The label
  comes from the code that adds the handler to the dashboard configuration,
  never from the message (`dashboardConfiguration`, `WindowManager.swift:112-125`;
  `SsfwMainHandler`, `SsfwHost.swift:267-284`). The generated ACL accepts `main`
  only from the exact origin `http://127.0.0.1:<livePort>`. The host reads
  `livePort` from the supervisor at each call, never from the page, and a port of
  0 means that `main` is refused (`dispatch`, `SsfwHost.swift:225-229`;
  `ssfwOriginMatchesLive`,
  `sigmashake-framework/generated/swift/Sources/SsfwContract/SsfwContract.swift:2683-2686`;
  the `main` window at `:2199`). The ACL of the build before accepted any loopback
  port (`http://127.0.0.1:*`). The legacy `ssgrpc` opacity channel and the `mas`
  purchase handler are gone. The in-frame navigation allowlist still lets the
  dashboard window load any `http` or `https` page on `127.0.0.1` or `localhost`
  at any port (`allowsInFrame`, `WebDownloadDelegate.swift:289-299`). A page on
  another port is not the ACL origin, so it gets no `main` call. On the store
  lane the dashboard also gets a static document-start seed with constant values,
  for the main frame only, with no handler (`WindowManager.swift:112-121`). The isolation of hosted plugin frames
  inside this webview is a gap: see Surface 3.
- Spoofing (generated error pages): when the serve does not answer, the shell
  loads a generated page into the dashboard webview (`show`,
  `ShellPolicy.swift:39-47`). The page text comes from the generated
  `ssfwErrorPage` of sigmashake-framework, which this review did not read. The
  page has a Reload link to the live root `http://127.0.0.1:<livePort>/` with no
  token. The shell adds the token to one navigation only: a main-frame click
  whose URL is exactly that root, on a page that the shell loaded itself, while
  the current URL is `about:blank` (`reloadTarget`, `ShellPolicy.swift:49-56`;
  `WebDownloadDelegate.swift:175-184`). Any other navigation keeps its own URL
  and gets no token.
- Tampering: web assets are read-only from the signed app bundle
  (`Resources/views/...`). The scheme handler maps `ssgview://app/<view>/<path>`
  to bundle resources only; no path escapes the views root.
- Information disclosure: dashboard traffic is localhost loopback (no TLS by
  design; no network exposure). The web inspector (`developerExtrasEnabled`) is
  off in a release build. A dev build, or `SSG_DESKTOP_DEVTOOLS=1`, turns it on.
  The MAS build never has it (`DevtoolsPolicy.swift:11-14`,
  `WebViewController.swift:44-53`).
- DoS: a wedged WebContent helper is isolated by Apple; the host survives a
  WebContent crash. When the WebContent process stops, the shell reloads after a
  delay from the generated policy. After the crash cap of the time window it
  shows the generated error page (`handleTermination`,
  `ShellPolicy.swift:82-102`; `WebDownloadDelegate.swift:229-231`). The reload
  uses the token-gated URL of the live port. With no live port it shows the
  serve-down page, and it never reloads an old URL, which can carry the token of
  an old port (`ShellPolicy.swift:95-99`). The recovery never restarts the
  serve. After a wake from sleep the shell checks `/healthz` on the live port,
  then reloads the view or shows the serve-down page; it never restarts the serve
  (`handleWake`, `ShellPolicy.swift:140-159`). A generated feature probe runs
  one time in the first page of the live port, in the client content world
  (`runOnce`, `ShellPolicy.swift:211-221`).
- Elevation: WKWebView JS runs in Apple's sandboxed helper, never in the host.

## Surface 2 — `ssgview://` custom URL scheme

- Tampering / EoP: the handler (`ViewSchemeHandler.swift`) resolves only into
  the bundle's `Resources/views/` tree; it reads and replies synchronously on the
  main thread with local files. The handler does not check the host of the URL.
  It checks the scheme and reads the path (`start`,
  `ViewSchemeHandler.swift:60-68`), so `ssgview://<any-host>/<view>/...`
  resolves into the same views root. The host `app` is fixed by the loader
  (`ViewScheme.url`, `ViewSchemeHandler.swift:8-10`) and by the generated ACL,
  which accepts only the origin `ssgview://app` for the setup and wizard windows
  (`sigmashake-framework/generated/swift/Sources/SsfwContract/SsfwContract.swift:2200-2201`).
  A page under another host would get the same files and no bridge. The handler
  resolves symlinks in both the views root and the requested file before the
  containment check (`containedFileURL`, `ViewSchemeHandler.swift:25-32`). That
  change is covered by tests written on Linux. Their suites passed in the green
  full-suite runs of the Mac peer on 2026-10-28 (see Surface 4, gap (f)). There
  is no remote fetch on this scheme.
- Spoofing: the scheme is non-reserved and matches exactly the URLs
  `WindowManager` loads; module scripts get a normal (scheme, host) origin so
  same-origin imports resolve without granting cross-origin powers.

## Surface 3 — native RPC bridge (`ssfw` script-message channel)

- Tampering / Injection: the bridge (`RPCBridge.swift`) registers two
  script-message channels on the setup and wizard windows: `ssfw` and
  `ssfwReady` (`readyChannelName`, `RPCBridge.swift:27-28`, `:103`, `:105`). It
  ignores any other channel (`:140-141`). The page posts a v1 envelope of the
  generated sigmashake-framework contract. The generated dispatcher checks the
  envelope, the method, the window and origin, the grant, then
  the params, before it calls a handler (`dispatch`,
  `sigmashake-framework/generated/swift/Sources/SsfwContract/SsfwContract.swift:3103-3152`;
  the shell calls it at `SsfwHost.swift:225-229`). The window label comes from
  the attached webview, never from the message (`RPCBridge.swift:145-148`). A
  webview that is not attached gets the empty label, and the dispatcher denies
  it because that window is not declared (`:161-163`;
  `sigmashake-framework/generated/swift/Sources/SsfwContract/SsfwContract.swift:2751-2753`).
  The native side then dispatches a **fixed allowlist** of named methods in two
  disjoint sets: 4 setup methods (`SetupRPC.swift:5-10`) and 15 wizard methods
  (`WizardRPC.swift:9-25`), for example `setProfile`, `listAgents`,
  `setAgent`, `skipAgent`, `finishWizard`, `finishWizardToPath`,
  `runInstall`. There is no "run arbitrary command"
  method (`RPCBridge.swift:150-158`). The host answers a third group itself,
  with no `SetupRPC` or `WizardRPC` handler: `getHostLane`,
  `setTermsAccepted`, `getPendingNavigation`, `desktopHostInfo`,
  `saveBlobDownload` and `setWindowOpacity`. The code of these methods is in
  `SsfwHost.swift:100-123` and `:174-179`. Each is a fixed method of the contract, and the grants decide per
  window which of them a window may call (`ssfwGrants`,
  `sigmashake-framework/generated/swift/Sources/SsfwContract/SsfwContract.swift:2204-2210`).
  The sign-in and store methods are gone: `signInWithToken`, `getStoreState`,
  `purchasePro` and `restore` answer `unknown_method` on every lane and start
  no process (`SsfwHostTests.swift`, `SsfwCellsTests.swift`). The bootstrap script is
  injected for the main frame only (`RPCBridge.swift:30-36`). The dashboard
  window has no legacy channel any more: `ssgrpc` and the `mas` handler are gone.
  Its one `ssfw` channel is in Surface 1. This review did not run the generated
  dispatcher on macOS.
- Elevation (gap: no main-frame check on the dashboard channel):
  `SsfwMainHandler` takes a message from any frame of the dashboard webview. It
  has no main-frame check, and the origin that it passes on is the origin of the
  frame that sent the message (`SsfwIncoming`, `SsfwHost.swift:246-265`;
  `SsfwMainHandler`, `SsfwHost.swift:267-284`). So the isolation of a hosted
  plugin document from the `main` grants (`saveBlobDownload` and `setWindowOpacity`) rests on two things: the
  exact origin match against the live port, and the serve showing the plugin
  document in a sandbox without `allow-same-origin`, which gives it an opaque
  origin. The shell does not enforce the second one. This review took it from
  the plugin documents of the serve and did not check it. A plugin frame that
  the serve served from the live-port origin would get those calls. The gap is
  not closed.
- EoP: handlers that shell out invoke `ssg … --json` with **argv arrays**, not
  shell strings — no shell metacharacter interpolation, so a malicious `params`
  value cannot break out into a new command. `Shell.run` starts the child with
  `ExactSpawn.spawn` (`Shell.swift:71`). That function calls `posix_spawn`
  with a C argv array and a C envp array. Each element is a `strdup` copy of
  the UTF-8 bytes of one Swift string (`ExactSpawn.swift:68`, `:72`, `:76-78`,
  `:111-113`). A NUL byte in any argument, path or environment text fails the
  spawn with EINVAL, so no child gets a text that a NUL byte cut short
  (`ExactSpawn.swift:31-40`). No shell parses the arguments. The child gets
  `/dev/null` as stdin (`ExactSpawn.swift:45`). Foundation `Process` converts argv and
  environment text to NFD on macOS. `ExactSpawn` does not, so the child gets the
  bytes that the shell holds (`ShellByteExactnessTests.swift:38-63`). The shell
  makes the path of `ssg` absolute and checks the code signature first
  (`Shell.swift:12-27`). The spawn sites in Sources
  are: `posix_spawn` at `ExactSpawn.swift:72` (reached from `Shell.swift:71`,
  `DaemonSupervisor.swift:1334`, `PluginDaemons.swift:288` and
  `ChildLifetime.swift:149`, which starts the lifetime watchdog). `PluginDaemons`
  spawns the two plugin daemons with `ExactSpawn.spawn` and arms a second
  watchdog through `ChildLifetime.launcher` (`PluginDaemons.swift:97-99`). No
  `Process()` is left in Sources.
  **Known limit (timeout):** after a timeout `Shell.run` sends SIGTERM, polls for
  1 s, then sends SIGKILL, and it does not wait for the end of the stream
  (`Shell.swift:29-39`, `:95-97`). Output that the read handlers have not read
  yet is dropped. The result carries the timeout status (-2).
  **Gap (TOCTOU):** the signature check reads the file by path, and the spawn
  opens the path again. macOS has no `fexecve`. A same-user attacker who can
  write to the folder of `ssg` (the app bundle or `~/.sigmashake/bin`) can swap
  the file between the two steps. A long-lived child gets a second check of the
  running process after the spawn (`DaemonSupervisor.swift:1360-1380`,
  `SsgRunningCodeCheck.swift:33-44`). A one-shot `runSsg` child gets none.
  The same gap holds for the two plugin daemons: the file check reads the
  bundled path and the spawn opens it again (`PluginDaemons.swift:262-264`,
  `:288`). They get the check of the running process after the spawn too
  (`:305-313`). The gap is not closed.
- Closed risks (since the review of 2026-10-28): (1) The free-text query of
  `listHubRulesets` goes to `ssg hub search` as one argv item. A query that
  starts with `-` would be read as a flag, so the shell refuses it
  (`WizardRPC.swift:194-197`). The other values from the page that reach argv
  are checked first: the agent id (`clientParamError`, `WizardRPC.swift:437-440`;
  passed as `--client=<id>`, `:232`, `:343`) and the ruleset id of `hub pull`
  (`isValidRulesetId`, `:442`, used at `:370`). (2) The license gate is removed
  (decision of 2026-12-19: SigmaShake is open source and free). The dispatcher
  grants every call that its window grant allows (`ssfwDecide`,
  `sigmashake-framework/generated/swift/Sources/SsfwContract/SsfwContract.swift:2748-2762`). No `license.jwt` is read. The first item is closed in
  the code. This review ran no test of it.
- Repudiation: governance decisions and `ssg` actions are logged by `ssg`
  itself (audit log) and by the desktop `Log.line` per-day log.

## Surface 4 — daemon supervisor (`DaemonSupervisor` / `ssg serve` child)

- Spoofing (adopt): before adopting an already-running `ssg serve` on a
  dashboard port, the supervisor reads `/api/health` without a credential
  (`DaemonSupervisor.swift:627-632`) and classifies the serve
  (`ServeLifecyclePolicy.swift:90-103`, `DaemonSupervisor.swift:725-793`).
  A **same-version**, correctly rooted serve is a candidate for adoption. A
  correctly rooted serve of an older version that this install owns is also a
  candidate, for an in-place upgrade, and is never killed
  (`ServeLifecyclePolicy.swift:99-101`). The pid in the health answer is only a
  claim. The shell adopts the serve only when all of these hold: the pid runs
  the same `ssg` file as the app (`proc_pidpath`), the pid holds a LISTEN
  socket on the loopback port, and the running process passes the code identity
  check of its lane (`DaemonSupervisor.swift:1384-1404`,
  `SsgRunningCodeCheck.swift:46-63`). A daemon that the shell adopts must also
  be the holder of the daemon socket (`peerMismatchReason`,
  `DaemonSupervisor.swift:1630-1632`). A serve that fails the check is not
  adopted and not signalled. The supervisor then spawns a fresh cohort on the next
  free port (`DaemonSupervisor.swift:745-758`). A serve that this install
  does not own is left alone in the same way (the documented 0.1.76 regression
  of an adopted stale serve is covered by `DaemonFailoverTests`).
- Spoofing (reap): the shell signals a serve only after it proves the pid
  (`serveReapRefusal`, `DaemonSupervisor.swift:795-809`). The pid is above 1
  and is not the app. The holder did not start after `servd.pid` was written,
  when that file names it. The pid holds the listening socket on the port. Its
  command line is an `ssg serve` command line. The shell reads the start time
  before and after the proof. If it changed by more than 1.5 s, the shell sends
  no signal (`:763-776`, and again in `reapStaleCohort`, `:816-821`).
  **Gap:** `reapStaleServe` (`:592-625`, the `servd.pid` path) applies the
  start-time guard only (`:604`, `:613`). It has no command-line guard.
  `reapStaleDaemon` has both (`:528`, `:567-568`).
- Port ownership and the token: the dashboard token goes only to a port that
  the shell has proved. For a serve that the shell spawned, `start()` waits
  until the port answers `/healthz` **and** the spawned pid holds the listening
  socket (`waitForPortOutcome`, `DaemonSupervisor.swift:245-260`). The owner
  list counts only rows on `127.0.0.1`, the wildcard, or the IPv4-mapped
  loopback. A socket on `::1`, a tailnet address or a LAN address does not
  count (`:101-122`). A different holder gives `foreign`. The shell then ends
  its serve and tries the next port (`:1737-1745`). The MAS lane has ten ports
  (`:7`). The Developer ID lane has one port, 5599, so a foreign holder there
  fails the start with "No free port" (`:1701-1706`). The handles are published
  only after this proof, in one step that also checks that no `stop()` came
  meanwhile (`:1767-1775`, `:2122-2130`).
- Revoke: `DaemonSupervisor.handles` gives nil while the port is revoked
  (`:57-61`). Every caller in the shell that sends the token reads the port
  from it (`AppContext.dashboardPort`, `AppContext.swift:36`): the dashboard
  window (`WindowManager.swift:154`, `:190`, `:264`, `:293`, and the Reload link
  of a generated error page, `ShellPolicy.swift:49-56`), the pending-ask poller
  (`AttentionPoller.swift:164`), the dock badge (`DockBadgeController.swift:28`),
  the update notice (`UpdaterController.swift:132-139`), the wizard rules reload
  (`WizardRPC.swift:409-426`) and the terminal-exec subscriber, which reads port
  and token again at each connect (`AppDelegate.swift:191`). The plugin daemons
  are not in this list: see "Plugin daemons", gap (a). The port is revoked
  when the serve that the shell spawned exits (`serveExited`, `DaemonSupervisor.swift:988-998`),
  when a version reconcile ends the serve and until the new serve passes the
  owner proof (`:973-986`), when the adopted serve is gone (`:1009-1026`),
  and when another process holds the loopback socket of the adopted port
  (`:1028-1047`). The window leaves the origin at once: `showReconnecting` loads
  a local page with no token, no script and no link (`WindowManager.swift:272-276`,
  `AppDelegate.swift:53-61`). When a proven port is published, the window
  follows it (`WindowManager.swift:283-296`, `DashboardReadiness.swift:66-73`).
  A reload keeps the current path and query only on `127.0.0.1` and the live port
  (`WindowManager.swift:248-253`).
- Adopted-serve watch: an adopted serve has no child handle, so no exit handler
  tells the shell. The attention poller runs every 4 s. At each tick it checks
  the pid and the start time of the adopted serve (`AttentionPoller.swift:74-75`).
  It also asks `lsof`, off the main thread and one check at a time, who owns the
  loopback socket of the adopted port (`:76-83`). A dead pid, a changed start
  time, or a different owner revokes the port. For a serve that the shell
  spawned, the poller checks the child handle, so a reused pid does not look
  like the serve (`:142-150`, `:113-118`).
- Gaps in the port proof:
  (a) Per-request re-proof exists only on the MAS lane, and only for the
  supervisor's own calls (`masServeOwnsPort` and `dashboardCredential`,
  `DaemonSupervisor.swift:124-138`; callers at `:652`, `:688`, `:888`). The
  window, the poller, the dock badge, the updater and the wizard call
  `DashboardToken` directly. They rely on the revoke state.
  (b) The revoke is driven by events and by the 4 s poll. An adopted serve that
  exits can have a wrong holder on its port for up to about 4 s. The owner check
  of `:1028-1047` (`adoptedPortForeignOwned`) covers an adopted serve and a
  running serve that the shell spawned: when another process holds the loopback
  socket, the port is revoked. A serve that the shell spawned and that closes its
  listener but keeps running leaves no holder to compare, so that check does not
  revoke it: only its exit revokes.
  (c) `lsof` shows only sockets of the same user. At start, an empty or failed
  answer is "not proved" and the start fails closed. For an adopted port, an
  empty answer is "no evidence" and revokes nothing (`:1038-1039`).
  (d) The pid is a number. A process can leave after a check and another can take
  the pid (`SsgRunningCodeCheck.swift:7-11`).
  (e) With the token gate on, the token is not renewed on a restart (Surface 1),
  so a token that a wrong process got in one of these windows stays valid. With
  the gate off, which is the default (Surface 1), that serve does not write or
  renew the token file, so the shell finds an old value in it, or nothing. In
  that setup the proof protects what the window and the shell talk to, not a
  secret.
  (f) These checks were written on Linux. The Mac peer ran the full Swift suite
  twice on 2026-10-28 on checkpoint c7cc96b566, whose Sources and Tests are the
  same as the landed e8309bdfb71: 2611 tests, 2 skipped, 0 failures in both runs,
  and 93.05% line coverage. The follow-up of run dd7d93 (F313-F315) changed the
  supervisor, the spawn helper and `Shell` after that run. The claims of this
  surface that depend on those edits are proven on macOS only when the Mac run of
  that follow-up (folder `MAC-FU` of the run) is green. The code that changed
  after 2026-10-28 (the plugin daemons, the ssfw-only dashboard channel, the
  shell error pages, the rollback guards) has no
  Mac run on file for the review of 2026-11-13.
- Lifetime: by default, on every lane, the app binds `ssg serve` and
  `ssg daemon` to its own life. A quit ends them, and the `ChildLifetime`
  watchdog ends them after a crash or a force quit
  (`ServeLifecyclePolicy.swift:77-88`). The watchdog starts when the daemon is
  spawned and again when the serve is spawned, before the wait for its port, and
  also for a reconcile respawn, so a force quit while a child still starts leaves
  no child (`DaemonSupervisor.swift:1672`, `:1726`, `:940-942`). The Developer ID lane has one opt-in,
  "Keep terminal sessions after quit" (`KeepSessionsSetting`,
  `ServeLifecyclePolicy.swift:3-11`, off by default). With the setting off,
  all of them die with the app. This holds for the children that the app
  spawned, and for a kept serve that an earlier session of the app spawned
  (`OwnedServeRecord`, `ServeLifecyclePolicy.swift:13-32`). A serve that the app
  adopted and did not spawn, for example one that the CLI started, has no record.
  The app never binds it and never signals it
  (`DaemonSupervisor.swift:2193-2197`). With the setting on, a quit leaves `ssg serve`
  and its daemon running, by the choice of the user. They get `/dev/null` as
  stdout and stderr, so no broken pipe ends them
  (`DaemonSupervisor.swift:1299-1302`, `:1303-1329`, `:1329`, `detach()` at
  `:1838-1900`). A kept
  serve keeps listening on `127.0.0.1` after the app quits. The dashboard token
  gates it only when the token gate is on (Surface 1). The next launch adopts it
  only after the proof above. A child that the
  app spawned with pipes (the setting was off at that time) cannot be kept.
  `detach()` ends it through the stop path (`:1872-1881`). The toggle text says
  so: "applies after quit and reopen" (`AppContext.swift:237-255`,
  `MenuBarController.swift:141-149`). Update and rollback follow the setting.
  A Sparkle relaunch and a rollback quit through `gracefulShutdown`
  (`recordShutdownInitiator`, `UpdaterController.swift:90`, `RollbackController.swift:155`,
  `AppContext.swift:151-174`). By default they end the children. With the
  setting on they leave them (`ServeLifecyclePolicy.swift:78-84`). The next
  launch then adopts the old-build serve and asks it to hot-swap
  (`ServeLifecyclePolicy.swift:99-101`). "Quit and Stop SSG" still ends them
  (`:82`). The MAS lane always ends them (`:81`) and hides the row
  (`MenuBarController.swift:141-149`). While the setting is on, the watchdog still
  guards the children that have pipes (`DaemonSupervisor.swift:2153-2181`).
- No license gate (OWASP A01): the app starts `ssg` with no license check. The
  re-root to a new governed folder (`AppContext.swift:48`) and the cohort restart
  of the attention poller start `ssg` without a license read. Access to the
  dashboard stays behind the loopback bind and the serve token. The free and
  open source release removes the old entitlement control on purpose.
- Plugin daemons (Developer ID lane only): the shell also runs two signed plugin
  daemons as children: `sigmashake-vitals` on `127.0.0.1:7914` and `openrigd` on
  `127.0.0.1:7957` (`PluginDaemonSpec.all`, `PluginDaemons.swift:46-54`). The
  list is static: no user input names a daemon, a path or a port. The binary is
  `Contents/Resources/binaries/<name>` of the bundle and nothing else
  (`bundledBinary`, `PluginDaemons.swift:373-380`). A daemon starts only after
  `ssg serve` is ready (`startPluginDaemons`, `AppDelegate.swift:216-222`,
  called at `:162`). `startAll` refuses in the MAS build
  (`PluginDaemons.swift:123-129`). Before the spawn the shell runs the file
  preflight and the signature check in the team lane, with the identifier of the
  daemon (`:254-270`). After the spawn it checks the code identity of the
  running process and ends the child with SIGKILL when the check fails
  (`:305-313`). The shell owns a daemon only when the child holds the listening
  socket of the port (`ownerProof`, `:227-231`, used at `:203-207`): another
  holder ends the child and skips the daemon. The two daemons get their own
  `ChildLifetime` watchdog (`:97-99`, `:333-346`), they always end at a quit,
  with or without "Keep terminal sessions after quit" (`AppContext.swift:167`,
  `PluginDaemons.swift:361-371`), their stdout and stderr go through the
  redacting line logger (`:272-281`), and they get the full environment of
  `SsgPath.env()` (`:96`, `:285`).
  **Gap (a), port and token:** `SSG_DASHBOARD_URL` is set one time, at the spawn,
  from the port that the supervisor had proved at that moment, and the shell
  removes an inherited value (`environment`, `PluginDaemons.swift:34-42`; port
  read at `AppDelegate.swift:218`). `PluginDaemons` has no hook for a change of
  the port: its entry points are `startAll` and `stopAll`, called at
  `AppDelegate.swift:220` and `AppContext.swift:167`, and the port-state handler
  of the shell moves the window only (`AppDelegate.swift:53-61`). A daemon that
  already runs is not started again (`PluginDaemons.swift:163-165`). So a revoke
  or a restart of the serve on another port leaves the daemon with the old
  value, and the daemon is not stopped. The daemons read `dashboard.token`
  themselves, at each check, and send it in `X-SigmaShake-Token` to the
  `SSG_DASHBOARD_URL` address when they check an admin plugin token (vitals:
  `sigmashake-vitals/go/internal/server/plugintoken.go:186-193`,
  `sigmashake-vitals/go/internal/server/plugin_introspect.go:175-190`; openrigd:
  `sigmashake-openrig/internal/api/plugintoken.go:156-163`,
  `sigmashake-openrig/internal/api/plugin_introspect.go:127-139`). So "every
  caller that sends the token reads the port from `handles`" does not hold for
  them, and the token checks of the shell (Surface 1, "token in the shell") do
  not cover their read. With the token gate on, a local process that takes the
  old port can receive the token when such a check runs. With the gate off
  (Surface 1) the serve does not renew the file. Whether a request reaches
  that path without an admin token is not checked. The gap is not closed.
  **Gap (b), log file:** the shell starts `openrigd` with `--log-file` and the
  path `~/.sigmashake/logs/openrigd.log` (`arguments`,
  `PluginDaemons.swift:25-31`; path at `:251`), and `openrigd` writes that file
  itself, in append mode with the mode 0600 (`openLogFile`,
  `sigmashake-openrig/cmd/openrigd/main.go:66-85`). The redaction of the shell
  never sees those bytes. So the claim "the output of a child never reaches the
  disk as raw bytes" (next bullet) holds for `ssg` and not for `openrigd`.
  Whether `openrigd` writes a credential to its log is not checked. The gap is
  not closed.
  **Gap (c), adoption of a busy port:** when a plugin port is busy, the shell
  adopts the holder if `/healthz` answers with the expected header (vitals) or
  with a JSON body that has `service` and `"ok": true` (openrigd)
  (`startOne`, `PluginDaemons.swift:161-180`; `judge`, `:401-411`). The shell
  checks no pid, no executable path, no listener and no code signature, and any
  local process can send that answer. The adoption of a serve needs all of
  these checks (see "Spoofing (adopt)"). The shell sends no credential to an
  adopted daemon: its probe sends one GET with an `Accept` header
  (`probeIdentity`, `:382-399`). The log then says that the same daemon runs.
  The gap is not closed.
- Child output: the output of an `ssg` child never reaches the disk as raw
  bytes. A bound child (the default, and all of MAS) gets two pipes. A line logger reads
  each pipe and writes through `Log.line`, which redacts
  (`DaemonSupervisor.swift:1299-1330`, `:1498-1512`). Each logger holds its pipe
  until the end of the stream. A kept child gets `/dev/null`, which the code opens
  itself (`:1303-1329`). Its output is lost, and no file holds a secret (`:1329`).
  A build from before F294 wrote the raw output to
  `~/.sigmashake/logs/desktop-ssg-*.log`. Each spawn deletes those four files
  (`:1451-1461`, called at `:1299`).
  **Gap:** a serve that an older build started keeps its descriptor on the
  deleted file until it exits, so the raw bytes stay on disk and no path names
  them. Framing: the reader cuts the stream at `\n`, drops one trailing `\r`,
  drops an empty line, and turns invalid UTF-8 into U+FFFD. It keeps at most
  8193 bytes of one line and drops the rest of that line. It flushes the last
  partial line at the end of the stream, also after the child exits
  (`ChildLineAssembler`, `DaemonSupervisor.swift:1463-1512`,
  `ChildOutputRedactionTests.swift:177-273`).
- Redaction rules: one rule set, written for the Mac, Linux and Windows shells.
  A line is cut to 8192 bytes first. Then four patterns run in this order: Bearer,
  `name=value` pair, JSON member, JWT. The name list has 27 credential words. A
  name can have up to 16 more characters after the word
  (`Logging.swift:20-55`, `:73-105`). The 62-row table of inputs and outputs
  is `LogRedactionTests.swift:76-153`. **Known gaps (not removed by the rules):**
  a `Bearer` value of fewer than 8 characters; `Authorization: Basic`, YAML
  `token: value` and a secret in plain prose; a value with a space inside
  (`password=a b`); a credential name with more than 16 characters after the
  word, or with a non-ASCII letter inside; and a quoted value that spans two
  lines. The last one is gap G5. The first line is redacted, and the part on
  the next line stays (`LogRedactionTests.swift:211-217` pins it). The mask
  works on the key name, so a secret under a name that is not on the list is
  written as it is. The spec file of the rules is not in this repository. The
  committed form is the table in the test.
- Tampering / DoS: spawn/stop cycles never leak the port and re-spawn cleanly
  (`DaemonChaosTests`). Children are spawned with argv arrays through
  `posix_spawn`, each in its own process group
  (`DaemonSupervisor.swift:1334-1336`, `ExactSpawn.swift:62-65`). The lifetime
  watchdog has its own group too (`ChildLifetime.swift:149-151`). A group signal to
  the app, such as Ctrl-C under `swift run`, does not reach them. Every setup
  call of the spawn is checked, so a working directory that the system cannot
  set stops the start (`ExactSpawn.swift:27-66`). A working directory that does
  not exist never falls back to the cwd of the parent: the child starts in the
  home folder, with a log line, or the spawn fails with an error
  (`DaemonSupervisor.swift:1281-1296`). A single-instance
  flock guard (`SingleInstance`) prevents duplicate hosts.
- EoP: children run as the user. In the MAS lane they inherit the parent's
  sandbox container (`com.apple.security.inherit`) rather than minting their
  own; per-binary `cs.*` keys are evaluated per Mach-O (the Go `ssg` child needs
  none).
  **Gap (entitlements, Developer ID lane):** the signing walk signs every nested
  Mach-O under `Contents/Resources` with the app entitlements file
  (the `walkExecutables` and `codesignFile` steps of the signing script, which
  is not in the public source). That file holds
  `com.apple.security.device.audio-input` (`SigmaShakeDesktop.swift.entitlements:5`).
  So the bundled `ssg` and the two plugin daemons, which the build stages in
  `Contents/Resources/binaries` (the plugin daemon staging step), carry the
  microphone entitlement. No check in this review shows that any of them uses
  the microphone. The MAS build stages neither daemon. The gap is not closed.

## Surface 5 — login item (auto-start)

- EoP / Persistence: auto-start uses the sanctioned `SMAppService` Login Item
  (`LoginItemController.swift`), user-consented and **default-OFF**. There is no
  privileged helper, no setuid binary, and no system-wide daemon install.

## Surface 6 — file pickers / security-scoped bookmarks

- Information disclosure / EoP: file access in the MAS lane is limited to
  `com.apple.security.files.user-selected.read-write`; durable access to a
  user-chosen folder uses app-scoped security-scoped bookmarks
  (`SecurityScopedBookmarks.swift`) under
  `com.apple.security.files.bookmarks.app-scope`. The app cannot read arbitrary
  paths outside what the user explicitly grants.

## Surface 7 — auto-update (Sparkle, Developer ID lane only)

- Tampering: every appcast item is **EdDSA-verified** against the embedded
  `SUPublicEDKey` before install (armed, not inert); the appcast is fetched over
  HTTPS from `github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-mac-appcast.xml`. The signing
  private key lives in the signing Keychain, never in the
  bundle. The MAS lane disables Sparkle entirely (the App Store owns update
  integrity). Dependency: Sparkle 2.9.2 (MIT) — see
  `docs/supply-chain/license-audit.md`.
- Tampering (rollback download, Developer ID lane only): the menu action "Roll
  Back to Previous Version…" fetches an unsigned versions feed from
  `https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-mac-versions.json` and downloads the DMG
  that the feed names (`RollbackController.swift:60`, `:195-246`). The MAS build
  has no rollback (`:62`). Before any byte is fetched, the shell allows only an
  `https` URL on `github.com` (a path under
  `/sigmashakeinc/sigmashake/releases/download/desktop-mac-v`), with no
  port, user info, query or fragment, a path that ends in `.dmg`, and no dot
  segment or NUL (`isAllowedDownloadURL`, `RollbackController.swift:84-98`;
  used at `:201-203`). The feed filename must be a leaf name: not empty, not a
  dot segment, and with no `/`, `\` or NUL (`isSafeFilename`, `:100-103`). The
  download refuses any redirect that leaves `https` or that leaves the hosts `github.com` and `*.githubusercontent.com` (an exact suffix match; a GitHub release download answers with a 302 to that CDN)
  (`RollbackRedirectGuard`, `:41-55`, wired at `:126-128`). After the download,
  the shell compares the sha256 of the feed when the feed gives one, and it
  checks the detached Ed25519 signature of the DMG against the pinned key. A
  failure deletes the file and stops (`:213-232`). The redirect guard covers the
  download only: the fetch of the feed and of the signature file has none
  (`fetchData`, `:118-124`).
  **Gap (rollback destination):** the name check accepts any leaf name. It
  requires no `.dmg` suffix and no tie to the last path component of the URL.
  `downloadFile` removes any file that already has that name in `~/Downloads`
  and moves the download into its place (`:132-133`). That happens before the
  sha256 and signature checks run (`:213-232`), and a failed check deletes the
  destination again (`:216`, `:230`). So whoever controls the versions feed can
  make a rollback that the user started delete or replace a file in
  `~/Downloads` whose name the feed gives. It needs control of the feed and a
  click of the user. The gap is not closed.

## Review cadence and review log

Cadence. Review this threat model again in each of these cases:

- Before each release train that changes the version in `package.json`.
- When a change adds, removes or changes a surface in this document. A surface
  is a trust boundary: the `WKWebView`, the `ssgview://` scheme, the `ssfw`
  bridge, the supervisor and its children, the login item, the file pickers
  and the updater.
- When a new entitlement is added to a file in `Support/`.
- At least every 90 days, if none of the above cases occurs.

Each review adds one row to the log below. A row names the date, the
`package.json` version at the time of the review, the trigger, the surfaces that
were checked, and the result. The "Last reviewed" line at the top of this file
must show the date of the newest row.
`test/threat-model-review.test.ts` checks this format and checks that the
newest row lists every surface heading. It also enforces the cadence: it fails
when the newest row is more than 90 days old, or is dated in the future, or when
the version of the newest row is not the current version in `package.json`. So a
version bump, or 90 days without a review, fails the test until a new row is
added. `test/threat-model-cites.test.ts` resolves the cites.

An agent adds rows to this log. An agent does not sign. The operator signature
is a separate step, and it is pending for every row.

| Date | Version | Trigger | Surfaces checked | Result |
|---|---|---|---|---|
| 2026-10-28 | 1.0.15 | Follow-up F313-F315 (child watchdog, spawn helper) and the OWASP Top 10 re-check | 1, 2, 3, 4, 5, 6, 7 | Cites resolve: `test/threat-model-cites.test.ts` checks each file, line range and named symbol. An agent read the prose claims and no tool checks them. Residual risks stay as listed in the next section. |
| 2026-11-13 | 1.0.16 | Version bump to 1.0.16; re-check of the model against the code changed since 2026-10-28 (plugin daemons, ssfw-only dashboard channel, serve token gate default, rollback download guards) | 1, 2, 3, 4, 5, 6, 7 | Corrected in the model: the dashboard is not token-gated by default (the serve gate is off on a loopback bind with no `dashboard-auth.json`), the 30-day token expiry cite, the claim of a fixed host in the `ssgview` handler, the legacy `ssgrpc` and `mas` channels (gone; one `ssfw` channel on the exact live-port origin), the 8 + 18 allowlist text (host-answered methods), the spawn-site list, and the cites into RPCBridge, SsfwHost, WizardRPC, WindowManager, AppDelegate, SsgRunningCodeCheck and RollbackController. Added: the shell token controls, the generated error pages and crash recovery, the plugin daemons, the rollback download path, and the closed risks (hub search query, license signature and `exp`). The gaps listed in the residual risk section stay open, and none is claimed fixed. Agents read the code and the cites test checks only that a cite resolves: no tool checks the prose. Nothing was run on macOS for this review (no build, no test, no launch). |

## Out of scope / residual risk

- OWASP-LLM: no in-app LLM surface (`.security.toml` `surfaces` omits LLM).
- No automated CVE gate on the SwiftPM dependency tree yet (single dep,
  Sparkle, pinned exact — tracked as A06 "partial"). An operator-run
  `dep-audit` exists (its `dep-audit:verify` step fails on a result
  older than 35 days). No `.last-audit-result` is on file in the tree, so it has
  no result yet. The risk is narrowed on paper, not in evidence.
- No centralized SIEM forwarding from the desktop shell (A09 "partial").
- Open gaps that Surfaces 3 and 4 state in detail: the gap between the
  signature check and the spawn of `ssg` (TOCTOU); per-request re-proof of the
  port owner on the MAS lane only; a spawned serve that closes its listener and
  keeps running is not revoked; `reapStaleServe` has no command-line guard; the
  redaction rules have known gaps (G1-G5); the Mac run of the code after the
  follow-up F313-F315 is not on file yet (Surface 4, gap (f)).
- New open gaps of the review of 2026-11-13 (none is fixed):
  - The token gate of `ssg serve` is off by default on a loopback bind, so any
    local process that reaches the port gets the API with no credential
    (Surface 1).
  - `SsfwMainHandler` has no main-frame check. The isolation of a hosted plugin
    frame from the `main` grants rests on the exact origin match and on the
    opaque-origin sandbox of the serve, which the shell does not enforce
    (Surface 3).
  - The plugin daemons get `SSG_DASHBOARD_URL` one time at the spawn and are not
    updated or stopped on a revoke or a restart of the serve, and they read the
    token file themselves (Surface 4, "Plugin daemons", gap (a)).
  - `openrigd` writes its own log file, which the redaction of the shell never
    sees (Surface 4, gap (b)).
  - The adoption of a busy plugin port trusts an answer of `/healthz` that any
    process can forge (Surface 4, gap (c)).
  - A leaf file of `~/Downloads` that the rollback feed names is removed before
    the sha256 and signature checks (Surface 7).
  - The Developer ID signing walk gives the two plugin daemons the app
    entitlements, which include `com.apple.security.device.audio-input`
    (Surface 4, gap (entitlements)).

## Review log

Cadence: review this model at least every 90 days. Review it again after a
change to a cited subsystem. A review means: read each cited line, change the
text that the code no longer supports, then add one row below and update the
"Last reviewed" line at the top.

`test/threat-model-drift.test.ts` checks the cadence when a person runs it (no
job runs it for you). It fails when the last review is older than 90 days, when
the newest row below is not the "Last reviewed" date, when a cited file is
missing, or when a cited line is past the end of its file. It does not check
that a cited line still says what the model claims: a reviewer does that.

| Date | Reviewer | Scope |
|---|---|---|
| 2026-10-28 | agent, operator signature pending | All seven surfaces. Cites re-checked against the code. Review log and drift test added. |
| 2026-11-13 | agent, operator signature pending | All seven surfaces. Text and cites re-checked against the code changed since 2026-10-28 (details in the review log above). |
