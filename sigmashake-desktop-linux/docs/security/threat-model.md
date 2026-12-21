# sigmashake-desktop-linux — Threat Model

STRIDE per surface. Scaffolded 2026-08-05. No full owner review is recorded. See `.security.toml` for
the full control-by-control OWASP/MITRE mapping this summarizes.

The file:line cites in this document were checked against the code on 2026-10-27
(wave 4), and again after the last wave-4 code change (slice W4-DRIFT-L; code read only, no test run). That check is not an owner review.

## What this is

The native Go + Wails v2 Linux desktop shell that supervises `ssg daemon` +
`ssg serve` and hosts the governance dashboard SPA. This IS a shipped,
customer-installed binary (unlike most other services reviewed alongside
it), so its threat model matters for real users.

## Surfaces

### Loopback dashboard HTTP (`ssg serve`, bound `127.0.0.1`)

**Assets.** The dashboard token, the governance rule DB, session state.

| STRIDE | Threat | Mitigation |
|---|---|---|
| **S** | Remote host tries to reach the dashboard | `ssg serve` binds `127.0.0.1` exclusively: the shell starts it with `serve --port <n>` and no `--host` flag (`internal/daemon/reconcile.go:245-246`); no external port exposed |
| **I** | Dashboard token leaks via URL bar / logs | `?token=` query param (percent-encoded with `url.QueryEscape`) is visible in the WebView URL bar (`app.go:825-844`, token appended at `:1514-1520`) — known gap, tracked as A07 `partial` in `.security.toml`. The dashboard token does not rotate when `ssg serve` restarts: gov reads it from `~/.sigmashake/dashboard.token` and keeps it (`loadDashboardToken`, `sigmashake-gov/go/internal/server/server.go:808-839`). The old token stays valid for any process that holds the old port, so the shell revokes the port (see the next rows) |
| **T** | Subprocess command injection via `exec.Command` | All `ssg` subprocess calls use an args slice, no `shell=true` (`app.go:1389`, `:1442`, `:1536`; `internal/daemon/reconcile.go:361`; `internal/daemon/daemon.go:1005`) |
| **S/E** | A page of another origin posts to the shell bridge once the webview is on the dashboard origin | The `ssfw` script message handler (the only one of the webview) accepts a message only when the top-level page origin equals the dashboard origin exactly, and the dispatcher ACL for window `main` limits the methods (`internal/ssfwview/ssfwview.go:84-96`, `internal/ssfwview/ssfwview_linux.go:78-84`, `internal/shellrpc/shellrpc.go`). Open residual: WebKitGTK does not report the sender frame, so a cross-origin sub frame inside a dashboard page is not told apart from its parent (`internal/ssfwview/ssfwview.go:85-87`) |
| **D** | The shell dies and leaves a loopback `ssg` process bound to a port | Default: on Linux the kernel sends SIGTERM to each `ssg daemon` and `ssg serve` child that the shell started, when the shell thread ends (`internal/daemon/spawn_linux.go:31-33`, owner thread `:45-60`; `internal/daemon/spawn_unix.go:18-27`). By default every child that the shell started dies with the shell. A process that the shell only adopted has no such signal. Opt-in setting "Keep terminal sessions after quit" (off by default, not in Flatpak): each child that starts after the user turns it on is detached and stays running after a quit by the user's choice; the shell records it and takes it over at the next launch only when pid, start time, boot id and command line match (`internal/daemon/keepsessions.go:1-29`, `:83`, `:249-272`, `:292-321`); "Quit and Stop SSG" always stops it (`internal/daemon/stop_owned.go:10-24`). "Restart to update" stops every ssg process that the shell started or took over, also the detached ones, before it relaunches, and ignores the setting (`app.go:1857-1861`; a Flatpak install never self-updates) |
| **S/I** | A local process binds a default port (5599-5603) and names the pid of another process in `/api/health`; the shell then signals that pid, adopts the listener, or sends it the dashboard token | The pid is only a claim, so the shell proves it before any of the three. The proof needs all of: the pid holds a LISTEN socket on the port, and that socket is on `127.0.0.1`, `0.0.0.0`, `::` or `::ffff:127.0.0.1` (`internal/daemon/daemon.go:1364-1388`, `:1390-1409`, `:1260-1272`); the command line is an `ssg` `serve` (`:1411-1426`); the start time is stable and equals the recorded start time when the owned record names the pid (`:1440-1461`). Any fact that the code cannot read fails the proof. An adopt also needs `/proc/<pid>/exe` to be the same file as the `ssg` of this app, except for a serve that runs under the `sigmashake-ssg-serve.service` user unit (`refuseAdopt`, `:1296-1312`, `exeRefusal`, `:1314-1327`). A refused listener is not adopted, not signalled and gets no token; `Start` takes a free port (`:936-958`, `:637-656`). The signal goes through a pidfd that opens before the proof, and with no pidfd the shell sends no signal (``, `spawn_linux.go:13-23`). Probes of `/api/health` send no token (`daemon.go:258`, `:419`, `:465`, `reconcile.go:150`). Residuals: Linux has no code-signature check of `ssg`, so the exact file is the whole rule; `isSsgServeArgv` passes any later argument that equals `serve` (`ssg daemon --mode serve`), and the socket and start-time checks still apply |
| **I** | The serve child dies, or a recycle respawn finds a foreign process on the dashboard port, and the dashboard token then flows to that process | After a spawn the shell proves that its own child holds the port, and it kills the child and takes the next free port if not (`internal/daemon/daemon.go:893-921`). `IsAlive` is false for a child that does not hold its port (`:555-570`). Every watchdog tick, `ForeignOwnsPort` finds a loopback listener that is not the serve (for an adopted serve: pid gone, start time changed, or another socket owner) (`:579-600`, `:1036-1045`). The shell then revokes the port at once: `InvalidatePort` makes `Port()` give 0, the live port is set to 0 (the updater, attention and the exec watcher send nothing), the window leaves the dashboard origin for the setup splash and forgets the navigation that carries the token, and the serve restarts on a proven port (`app.go:1005-1029`, `:636-641`, `daemon.go:1161-1171`, `internal/winopts/winopts.go:77-98`). A recycle shutdown, a reexec request and Quit and Stop SSG are proven first (`reconcile.go:476`, ``, ``, `stop_owned.go:15-18`). Gaps: there is no per-request re-proof on Linux (it exists only in the macOS MAS lane). The owner check runs once per watchdog tick (`app.go:497`), so a foreign listener can receive a token for up to one tick (30 s) before the shell revokes. A page that is already loaded keeps calling its old origin until the window leaves it. The proof is read from `/proc` and is not atomic with the later request (the pid or the socket can change after it) |
| **I** | A credential in the output of a child or in a log line is written to `~/.sigmashake/desktop.YYYY-MM-DD.log` | Child output is framed line by line: split at `\n`, one trailing `\r` dropped, an empty line dropped, at most 8193 bytes of a line kept, the partial last line flushed at the end of the stream (`internal/daemon/daemon.go:1180-1246`). Every line goes through `RedactLogLine` before it is written (`internal/daemon/filelog.go:118-128`, `:227-238`): the line is capped at 8192 bytes with a ` [line truncated]` marker (`:112-125`), then four ordered patterns remove a `Bearer` value, a `name=value` pair, a JSON member and a bare JWT (`:96-110`, `:197-217`). A name that ends in one of 27 credential words, with up to 16 more name characters, is a credential name (`:40`, `:51`, `:83`). The rules are the shared rules `REDACT-RULES.md` (round 3; a shared golden file under `sigmashake-framework` is a follow-up). Known gaps, kept on purpose: G1 a `Bearer` value under 8 characters; G2 `Basic` credentials, YAML `token: value` and a secret in prose; G3 a value with a space; G4 a credential name with more than 16 characters after the word or with a non-ASCII letter inside; G5 a quoted value that spans lines (the part on the next line stays). A child that was detached by the opt-in setting writes to `/dev/null` and is not logged (`keepsessions.go:191-197`) |

### Self-update pipeline (`internal/update/update.go`)

**Assets.** The installed binary itself.

| STRIDE | Threat | Mitigation |
|---|---|---|
| **T** | Tampered update bundle swapped in | SHA-256 verified before staging (`update.go:374-379`, `downloadAndVerify`) and again before the binary swap (`applyStagedTarball`, `update.go:601-607`; `verifyStagedSha`, `update.go:642`). The Ed25519 signature is checked at staging time only (`update.go:381-385`, `VerifyStagedBundle` `:351-404`). It is not checked again before the swap, so a local process that can write the staged tarball and the state file can change both (open residual) |
| **T** | Signed-update bypass | `UPDATE_SIGNING_PUBKEY` is armed with a real 88-hex-character Ed25519 SPKI key (`update.go:30`). `VerifySignedUpdate` (`update.go:155-186`) runs six ordered checks and fails closed. `checkManifestSignature` is at `update.go:188-209`. Residual: the empty-string branch (`update.go:160-162`) still returns `Mode disabled`, so the arming is a constant and not an invariant; the key is resolved by `updateKeyForKid` (`update.go:1004-1019`, called at `update.go:233`) from a table with one entry (`update.go:998-1000`) that maps the kid `desktop-update-v1` to the armed key, and an empty or unknown kid is refused |
| **R** | A failed update leaves the app unbootable | Rollback on rename failure (`swapBinary`, `update.go:686-698`); previous binary kept as `<exe>.old` for one generation (`update.go:687`) |

### Cross-machine attention poller (`internal/attention`)

**Assets.** The dashboard bearer token of each peer; the operator's trust in the pending-approval count.

The only destinations are the local daemon (`127.0.0.1`) and the operator-authored peers in `~/.sigmashake/attention-peers.json`. The peer request carries the peer token in the `X-SigmaShake-Token` header (`attention.go:449`).

| STRIDE | Threat | Mitigation |
|---|---|---|
| **S** | A poisoned or mistyped peer entry points the poller at a non-peer destination (SSRF) | `validatePeerURL` (`sources.go:149`, applied at `sources.go:110`) keeps only a bare `http`/`https` origin: no userinfo, path, query or fragment, and no unspecified, multicast or link-local IP literal (this includes `169.254.169.254`). An entry that fails is skipped with a log that does not print the URL. Test: `peer_guard_test.go` `TestValidatePeerURL_Table`, `TestBuildSources_RejectsUnsafePeerURLs` |
| **I** | A peer answers 3xx so the token in the next URL goes to another host | The default client refuses every redirect (`refuseRedirect`, `attention.go:42`, wired through `newPeerClient` at `attention.go:142` and `:283`). Test: `TestDefaultClient_RefusesRedirect` |
| **D** | A hostile peer streams an unbounded body into the shell | `readBounded` caps every peer body at 1 MiB (`maxPeerBodyBytes`, `attention.go:27`; used at `attention.go:304` and `:467`); an oversized body is a failed poll, never a truncated parse. Tests: `TestPollSource_OversizedHealthBody_Excluded`, `TestFetchPendingRows_OversizedBody_Errors` |
| **I** | Peer token read off the wire (plain `http://`, token in the query) | NOT mitigated in code. Tailnet transport is WireGuard-encrypted, but nothing in the shell requires it. Open: see `.security.toml` `[notes].token_in_url` |
| **S** | A host name resolves, or is rebound by DNS, to an unspecified, multicast or link-local address (for example `169.254.169.254`) | The default client dials through `denyDialAddr` (`attention.go:78`, the `net.Dialer` Control installed by `newPeerClient`, `attention.go:142`), which refuses those RESOLVED addresses before connect; the client uses no proxy, so there is no route around the check. Tests: `TestDenyDialAddr_Table`, `TestDefaultClient_RefusesUnspecifiedAtDial`, `TestNewPeerClient_NoProxyAndRedirectRefused` |
| **S** | A host name resolves to a public address (a poisoned peer entry that names a public host) | Mitigated: the dial policy refuses at dial time any resolved address that is not loopback or Tailscale (`checkDialAddr`, `attention.go:94-114`; `tailnetPrefixes`, `attention.go:50`) unless the peer entry sets `allowPublic` and uses an https url (`attention.go:87-92`). Open: a peer entry with `allowPublic`, and an `http://` tailnet peer |

### Opt-in lifecycle telemetry (`internal/telemetry`)

**Assets.** The privacy of the operator: what the shell tells a collector.

Off by default. It starts only when the operator sets `SSG_OTEL_ENDPOINT` (`telemetry.go:76-85`; started at `app.go:369`). The destination is that one operator-set URL.

| STRIDE | Threat | Mitigation |
|---|---|---|
| **I** | The shell sends private data to the collector | The event schema is closed: an event name from a fixed set, the app version, the OS, the uptime and a daemon-healthy flag. The fields are private, so a caller cannot attach text, a path, a URL or an error (`telemetry.go:31-48`, payload at `:367-390`). Emit calls are at `app.go:350`, `:672` and `:674` |
| **D** | A slow or hostile collector blocks the shell or grows its memory | `Emit` only queues in a bounded in-memory buffer and does no I/O (`telemetry.go:22`, `:135-142`, `:210-222`). A POST has a 2 s timeout, a 4 KiB response cap and a 4 MiB request cap (`telemetry.go:25-27`, `:312`, `:325`) |
| **S** | The endpoint is mistyped or points at a non-collector host | `Init` starts only when `validEndpoint` accepts the value: https, or http on a loopback host; a host; no user info; no unspecified, multicast or link-local address. A refused value keeps telemetry off and logs one line without the value. The client refuses every redirect (`refuseRedirect`). Tests: `TestValidEndpoint_Table`, `TestInit_RefusesUnsafeEndpoint`, `TestInit_ClientRefusesRedirect`. Residual: a public https host that the operator names is trusted, because the operator owns the value |

## Abuse cases and the test that covers each

Each row names a test function. `test/sast/design_docs_test.go` `TestThreatModelAbuseCasesNameExistingTests` fails when a named test does not exist in the repository. That test checks the name only. It does not check that the named test covers the abuse case.

| Abuse case | Test |
|---|---|
| A tampered update bundle (wrong SHA-256) is offered | `TestDownloadAndVerify_ShaMismatchEmitsAuditEvent` |
| An update manifest has a forged signature | `TestVerifySignedUpdate_BadSignature` |
| A validly signed manifest of another platform is offered | `TestVerifySignedUpdate_RefusesForeignPlatform` |
| An older release is offered as an update | `TestIsDowngrade_Table` |
| A manifest or notice names a host outside the update allow list | `TestReleaseHostAllowed` |
| A page of another origin asks for the microphone | `TestMicgate_DecideMatrix` |
| A page of another origin posts to the ssfw bridge | `TestMessage_ForeignOriginEmitsOneAuditEvent` |
| A page of another origin asks the main window channel for the store state | `TestSsfwLane_MainChannel_ForeignOriginGetsNoAnswer` |
| A poisoned peer entry names an unsafe URL | `TestValidatePeerURL_Table` |
| A peer name resolves to the cloud metadata address | `TestDenyDialAddr_Table` |
| A peer answers with a redirect | `TestDefaultClient_RefusesRedirect` |
| A peer streams an oversized body | `TestPollSource_OversizedHealthBody_Excluded` |
| The telemetry endpoint is a hostile URL | `TestValidEndpoint_Table` |
| A credential is written in a log line | `TestRedactLogLine_Table` |
| A hostile process holds the dashboard port | `TestForeignOwnsPort` |
| A script of the embedded views builds markup from data | `TestEmbeddedScriptsHaveNoInjectionSinks` |
| `ssg init --list --json` returns a glyph with script or a link (the wizard parses it with DOMParser) | `TestListAgentsFiltersGlyphFromSsg` |
| The event stream carries a command to run | `TestExecsubNeverImportsProcessPackages` |
| A flood of events fills the log disk | `TestLogLine_SizeCapDropsAndCounts` |

## Explicitly out of scope / low residual risk

- Multi-tenant / RBAC — this is a single-user desktop app, not a shared
  service; there is no account system to have RBAC over.
- WebKitGTK version pinning — system-package-manager controlled, not pinned
  in `go.mod` (A06 `partial` in `.security.toml`).

## Findings tracker

| # | Finding | Severity | Status |
|---|---|---|---|
| 1 | Dashboard token appended as `?token=` query param (visible in URL bar/logs) | low (loopback-only mitigates) | open — tracked in `.security.toml` A07 |
| 2 | `UPDATE_SIGNING_PUBKEY` was unarmed. It is now armed (`update.go:30`). Residual: arming is a constant (`update.go:160-162`), the kid table (`update.go:998-1000`) holds one key, there is no key-rotation drill, no Ed25519 re-check before the swap | low | partly closed — see `.security.toml` `[notes].no_key_rotation_drill` |
| 3 | The structured security-event log (`SECEVENT` lines in `desktop.YYYY-MM-DD.log`) has a size cap and a 30-day prune, counts lines it cannot write, and covers lifecycle, CSP, update, peer, RPC-origin and serve-ownership events. No alert, reader or SIEM consumes the file, and a day file at the size cap drops later lines (security events too) with only an in-memory count | low | partly closed — see `.security.toml` A09 and D3_DETECT |
| 4 | No per-request re-proof of the serve listener: the owner of the port is proven at adopt, at spawn and once per watchdog tick (30 s), not before each request that carries the dashboard token. The macOS MAS lane has a per-request gate. This lane has none | low (needs a local process that takes the port) | open — `.security.toml` `[notes].serve_ownership_proof` |
| 5 | A quoted credential value that spans two log lines keeps its second part (gap G5 of `REDACT-RULES.md`); other known redaction gaps are G1 to G4 | low | open — `.security.toml` `[notes].log_redaction_rules` |
