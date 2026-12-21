# SigmaShake Desktop (Windows / native C#) — Architecture Contract

This is the **single source of truth** for the native C# rewrite of SigmaShake
Desktop. Native shells are linux=Wails, mac=Swift, windows=C#/WinForms. This
host is **.NET 8 WinForms + WebView2** and reuses the exact same "web UI
technique": the dashboard is the localhost SPA served by `ssg serve`, loaded
straight into an embedded WebView2 — we never re-bundle it.

Every agent implementing a slice MUST conform to the namespaces, type names, and
method signatures defined here so the independently-written files compile
together. For daemon lifecycle, `sigmashake-gov/go/` is the reference; for
views, `shared/desktop-views/`. Windows is the only target — drop the
`darwin`/`linux`/MAS code paths.

---

## 1. Technology choices (fixed — do not deviate)

| Concern | Choice |
|---|---|
| Runtime | .NET 8 (`net8.0-windows10.0.19041.0`, `TargetPlatformMinVersion 10.0.17763.0` — the Windows SDK projections supply `Windows.Services.Store` for the Store-lane distribution slice) |
| UI host | **WinForms** (`UseWindowsForms=true`) — `Form` hosting a `WebView2` |
| Web engine | `Microsoft.Web.WebView2` (Evergreen runtime) |
| Tray | WinForms `NotifyIcon` + `ContextMenuStrip` |
| Toasts | `NotifyIcon.ShowBalloonTip` (dependency-free, best-effort) |
| Native dialogs | `MessageBox` (About), `FolderBrowserDialog` (directory picker) |
| Registry | `Microsoft.Win32.Registry` (HKCU) |
| JSON | `System.Text.Json` (camelCase) |
| Process control | `System.Diagnostics.Process` + Win32 P/Invoke (Job Object) |
| Tests | xUnit |
| Single root namespace | `SigmaShake.Desktop` (sub-namespaces == folder names) |

No WPF, no third-party tray/toast packages. Keep the dependency surface minimal.

The whole UI process is a **tray-resident supervisor**: closing the dashboard
window does NOT quit the app. Only the tray "Quit" or "Quit and Stop SSG" action, the
end of the session (`SystemEvents.SessionEnded`), or an OS stop signal (Ctrl+C, Ctrl+Break,
console close, `PosixSignalRegistration`) quits. Every source runs the same
`DesktopApp.GracefulShutdown` before the Job Object ends the children
(`Integration/ShutdownSignals.cs`).

**Child lifetime.** By default every quit ends the `ssg` children (`DaemonManager.Stop`),
and the kill-on-close Job Object ends them if the shell crashes. The setting "Keep
Terminal Sessions After Quit" (`Integration/KeepSessions.cs`, off by default, not in the
Microsoft Store lane) changes this. When it is on, the children start outside the job,
the job limit is cleared, and a quit calls `DaemonManager.Detach` and signals nothing.
"Quit and Stop SSG", rollback and update always end the children. The next start adopts
the kept serve. A later session takes over a kept child only when `Daemon/OwnedProcessRecord.cs`
proves it (pid and start time of the record match the live process). A toggle applies at
once (`DaemonManager.ApplyKeepSessions`).

---

## 2. Project layout & file ownership

Solution: `SigmaShakeDesktop.sln`. Main project:
`src/SigmaShake.Desktop/SigmaShake.Desktop.csproj`. Test project:
`test/SigmaShake.Desktop.Tests/SigmaShake.Desktop.Tests.csproj`.

```
src/SigmaShake.Desktop/
  Program.cs                     Entry point. STAThread Main. Single-instance gate,
                                 fenced subsystem init (tray, updater, setup window),
                                 launch startup sequence, Application.Run(appContext).
                                 Also handles `--cli`/`--version`/`--status` headless flags.
  DesktopApp.cs                  ApplicationContext orchestrator. Owns windows, tray,
                                 daemon handles, startup sequence, action dispatcher,
                                 open-url/file-open routing, shutdown.
  AppInfo.cs                     static: Version (read from assembly), BundleId
                                 "com.sigmashake.desktop", channel.
  Core/
    Paths.cs                     SigmashakeHome() resolver.
    Logging.cs                   Log(line) -> ~/.sigmashake/desktop.YYYY-MM-DD.log.
    SsgPath.cs                   ResolveSsgBinary(), SsgEnv(), SsgBinName, version probe.
    TokenReader.cs               ReadToken() with mtime cache.
    DashboardToken.cs            WithDashboardToken(url, token?).
    ProcessRunner.cs             Spawn helpers + SpawnResult + capture helpers.
    SpawnDiagnostics.cs          FormattedSpawnError + diagnostics (Defender hint, etc.).
    UrlPolicy.cs                 IsInternal (127.0.0.1 / localhost / app.sigmashake.local
                                 exact hosts) + ShouldOpenExternally (http/https only).
    WebView2Runtime.cs           Missing-Evergreen-runtime classifier (load-failure ->
                                 IsRuntimeMissing) + ASCII remediation copy w/ bootstrapper URL.
  Daemon/
    DaemonManager.cs             scan/adopt/reap/spawn/stop (Go daemon lifecycle).
    DaemonHandles.cs             record DaemonHandles(...). + exceptions.
    PortProbe.cs                 ProbePort/WaitForPort/IsPortBindable/FindFreePort.
    ProcQuery.cs                 Win32 process-table queries (CIM via WMI):
                                 CheckPidLiveness, ProcessCmdline, ProcessStartTime,
                                 PidFileHolderReused, IsSsgDaemonCmdline.
    JobObject.cs                 Kill-on-close Job Object (P/Invoke). SuperviseChild(pid).
  Integration/
    SingleInstance.cs            Lockfile + PID-reuse guard. Acquire()/Release().
    Autostart.cs                 HKCU Run + desktop-prefs.json.
    DeepLink.cs                  HKCU\Software\Classes\sigmashake.
    FileAssociation.cs           .rules association (HKCU classes), best-effort.
    WizardState.cs               wizard.json (Load/Save/IsComplete).
    UpdateState.cs               desktop-update-state.json (dedup toasts).
    WindowState.cs               desktop-window-state.json (frame persistence).
  Ui/
    DesktopWindow.cs             Base WebView2 Form (env, virtual-host, frame persist).
                                 window.open/_blank: handles CoreWebView2.NewWindowRequested —
                                 internal hosts (UrlPolicy.IsInternal) navigate in place,
                                 external http(s) open in the OS default browser; popups
                                 are always suppressed (e.Handled = true).
    DashboardWindow.cs           Navigates to http://127.0.0.1:<port>?token=...
    SetupWindow.cs               Loads views/setup, hosts SetupRpcHandler bridge.
    WizardWindow.cs              Loads views/wizard, hosts WizardRpcHandler bridge.
    WebHost.cs                   Virtual-host mapping helper + EnsureCoreWebView2 env.
    ViewBridge.cs                RPC bridge over WebView2 web messages (see §4).
    TrayController.cs            NotifyIcon + ContextMenuStrip build + click dispatch.
    Menus.cs                     Pure BuildTrayMenu(state) -> List<TrayMenuItem>.
    Toasts.cs                    ShowNotification(title, body) via NotifyIcon balloon.
    Dialogs.cs                   ShowAbout(), PickDirectory().
  Update/
    Updater.cs                   GitHub Releases manifest checker + download + apply (see §6).
    UpdateUrlPolicy.cs           Host allowlist for the installer URL and for each redirect hop.
    OssNotice.cs                 The one-time open source notice (built in, and from the manifest).
  Rpc/
    Dtos.cs                      SetupStatus, WizardStateDto, AgentMetaDto, Hub/Plan DTOs.
    SetupRpcHandler.cs           Handles setup view requests.
    WizardRpcHandler.cs          Handles wizard view requests (shells ssg).
    SsgCli.cs                    Promise-style ssg shell helpers (init/auth/hub/list).
  Models/
    AgentMeta.cs                 Static AGENT_META catalog.
  assets/                        icon.ico, icon-256.png, tray-icon.ico, tray-icon-degraded.ico
  views/
    setup/index.html|index.css|setup.js
    wizard/index.html|index.css|wizard.js
  app.manifest                   PerMonitorV2 DPI, comctl32 v6, longPathAware, UTF-8.
test/SigmaShake.Desktop.Tests/   xUnit tests for pure logic (Menus, Paths, SsgPath,
                                 DashboardToken, ProcQuery parsing, SingleInstance cmdline).
build/publish.ps1                dotnet publish win-x64 single-file self-contained.
tools/                           (optional) doc + manifest helpers.
```

**Workflow file ownership (no two agents write the same file):**

- **Agent FOUNDATION** (written by lead before fan-out): csproj, sln,
  Directory.Build.props, app.manifest, .gitignore, this ARCHITECTURE.md.
- **Agent CORE**: `Core/*`, `AppInfo.cs`.
- **Agent DAEMON**: `Daemon/*`.
- **Agent INTEGRATION**: `Integration/*`.
- **Agent UI**: `Ui/*` (all of it), `DesktopApp.cs`, `Program.cs`.
- **Agent RPC**: `Rpc/*`, `Models/AgentMeta.cs`.
- **Agent WEBVIEWS**: `views/**` (shim + setup + wizard).
- **Agent UPDATE**: `Update/Updater.cs`.
- **Agent DOCS+TESTS**: `README.md`, `build/publish.ps1`,
  `test/**`.

---

## 3. Cross-referenced type & signature contract

All types live under `SigmaShake.Desktop.<Folder>` unless noted. Exact signatures
below are binding. `string?` = nullable. Methods are `public static` unless they
clearly hold instance state (DaemonManager, ViewBridge, windows, TrayController,
Updater are instance classes).

### 3.1 Core

```csharp
namespace SigmaShake.Desktop.Core;

public static class Paths {
    // SIGMASHAKE_HOME -> SIGMASHAKE_DIR -> %HOME% -> %USERPROFILE% -> profile, + "\.sigmashake"
    public static string SigmashakeHome();
}

public static class Logging {
    public static void Log(string line);           // best-effort, never throws
    public static string LogFilePathForToday();    // desktop.YYYY-MM-DD.log (UTC date)
}

public static class SsgPath {
    public const string SsgBinName = "ssg.exe";
    // order: %SSG_BIN% -> bundled hookw -> bundled console ssg
    //        -> ~/.sigmashake/bin/ssg.exe -> `where ssg.exe`
    public static string? ResolveSsgBinary();
    // overlay on Environment GetEnvironmentVariables: SSG_DESKTOP=1,
    // SSG_DESKTOP_VARIANT=csharp-winforms
    public static IDictionary<string,string> SsgEnv();
    public static string? BundledSsgVersion(string ssgPath);   // `ssg --version`, windowsHide
}

public static class TokenReader {
    public static string ReadToken();   // ~/.sigmashake/dashboard.token, mtime-cached, JSON {token} or raw
}

public static class DashboardToken {
    public static string WithDashboardToken(string url, string? token = null);
}
```

`ProcessRunner` / `SpawnDiagnostics` (CORE owns): a `SpawnResult` record
(`bool Ok`, `Process? Child`, `FormattedSpawnError? Error`), a
`FormattedSpawnError` record (`string Summary`, `string Detail`), and helpers:
```csharp
public static class ProcessRunner {
    public static SpawnResult Spawn(string exe, IEnumerable<string> args,
        IDictionary<string,string>? env, string? cwd, string label);   // windowsHide, piped stdio
    // capture combined stdout+stderr; returns (ok, exitCode, output, spawnError)
    public static Task<CaptureResult> CaptureAsync(string exe, IReadOnlyList<string> args,
        string? cwd, string label, int timeoutMs = 0);
}
```
`SpawnDiagnostics.Format(...)` produces the Defender/quarantine hint text used by
the daemon-spawn-failed setup stage (port `spawn-diagnostics.ts`'s Windows copy).

`AuthenticodeVerifier` (slice W5) calls `WinVerifyTrust`
(`WINTRUST_ACTION_GENERIC_VERIFY_V2`) and fails closed. `IsInstallerTrusted` gates the
downloaded installer (Certificate Table plus the signature, whole-chain revocation; a
revocation server that is offline does not refuse, because the SHA-256 digest and the
Ed25519 manifest signature bind the file). `CheckBundledSsg` refuses a bundled ssg binary
without a valid signature when the shell itself is signed. `WebViewPermissionPolicy`
allows Notifications and, in the direct lane, the microphone for the exact dashboard
origin. It denies the camera, and it denies the microphone in the Store lane.

### 3.2 Daemon

```csharp
namespace SigmaShake.Desktop.Daemon;

public sealed record DaemonHandles(Process? Daemon, Process? Server, int DashboardPort, bool Adopted);

public sealed class SpawnFailedException : Exception {
    public string Which { get; }                  // "daemon" | "serve"
    public FormattedSpawnError Formatted { get; }
}
public sealed class StaleUnreapableException : Exception {
    public string Which { get; } public int? Pid { get; } public string Diagnostic { get; }
}

public sealed class DaemonManager {
    public Task<DaemonHandles> StartAsync(string ssgPath, IDictionary<string,string> env);
    public void Stop(DaemonHandles? handles);
}
```
Daemon lifecycle (Go daemon is the runtime reference): DEFAULT_PORTS {5599..5603};
scan-and-adopt (same-version serve), reap version-mismatched cohort, reapStaleDaemon /
reapStaleServe (with the PID-reuse + unsignalable logic via `ProcQuery`),
spawn `ssg daemon` then `ssg serve --port <p>`, `superviseChild`
each via `JobObject`, `waitForPort` (probe accepts HTTP 200 **or 401** as up).
`StartAsync` throws `SpawnFailedException` / `StaleUnreapableException` on those
failure paths.

```csharp
public static class PortProbe {
    public static Task<bool> ProbePortAsync(int port, int timeoutMs = 250);  // GET /healthz, ok||401
    public static Task<bool> WaitForPortAsync(int port, int attempts = 60);
    public static Task<bool> IsPortBindableAsync(int port);
    public static Task<int?> FindFreePortAsync();
}

public static class ProcQuery {
    public enum Liveness { Alive, Dead, Unsignalable, NoPid, NoSuch }
    public static (Liveness liveness, int? pid) CheckPidLiveness(string pidPath);
    public static Liveness ProcessSignalable(int pid);
    public static string? ProcessCmdline(int pid);          // WMI Win32_Process CommandLine
    public static DateTime? ProcessStartTime(int pid);      // CreationDate
    public static bool PidFileHolderReused(string pidPath, int pid);  // holder started after pidfile mtime
    public static bool IsSsgDaemonCmdline(string cmdline);  // contains "ssg" + "daemon"
}

public sealed class JobObject {
    public static bool SuperviseChild(int? pid);   // assign to kill-on-close job; best-effort
    public static bool SetKillOnClose(bool kill);  // keep-sessions: clear (false) or set (true) the limit
}
```
ProcQuery is the C# analogue of `sigmashake-gov/go/internal/procsweep/procsweep.go` +
the workspace-hash code in `sigmashake-gov/go/internal/config/config.go`. Implement daemon socket/pid path helpers here too:
`DaemonSocketPath()`, `DaemonPidPath()`, `DaemonSocketLikelyExists(sock,pid)` —
the run dir is `~/.sigmashake/run/<hash>/` where `<hash>` matches the gov binary's
workspace hashing. **Read `WorkspaceHashFor` in `sigmashake-gov/go/internal/config/config.go` for the
exact hash derivation and replicate it** so the C# host and the ssg binary agree
on the socket/pid paths (this is load-bearing for adopt/reap).

### 3.3 Integration

```csharp
namespace SigmaShake.Desktop.Integration;

public static class SingleInstance {
    public static bool Acquire();   // ~/.sigmashake/desktop.lock, O_EXCL semantics, PID-reuse guard
    public static void Release();
    public static bool IsSigmaShakeDesktopCmdline(string cmdline);  // contains "com.sigmashake.desktop"
}

public enum AutostartResultKind { HkcuRun, Unsupported }
public sealed record AutostartStatus(bool Enabled, bool? Preference, string Method, string? Artifact, string Message);
public static class Autostart {
    public static AutostartStatus Status();
    public static AutostartStatus SetEnabled(bool enabled);
    public static (bool FirstRun, AutostartStatus Status) EnsureFirstRun();
    public static void MarkNotified();
    public static bool AlreadyNotified();
}

public sealed record DeepLinkStatus(bool Registered, string Method, string? Artifact, string Message);
public static class DeepLink {
    public static DeepLinkStatus Status();
    public static DeepLinkStatus Register();
    public static DeepLinkStatus Unregister();
    public static DeepLinkStatus EnsureRegistered();
}

public sealed record FileAssociationStatus(bool Registered, string Method, string Message);
public static class FileAssociation { public static FileAssociationStatus EnsureRegistered(); }

public sealed class WizardStateData {  // serialized camelCase: {profile,agent,authCompleted,setupCompleted}
    public string? Profile; public string? Agent; public bool? AuthCompleted; public bool SetupCompleted;
}
public static class WizardState {
    public static WizardStateData Load();
    public static WizardStateData Save(Action<WizardStateData> patch);  // atomic temp+rename, win-lock fallback
    public static bool IsComplete();
}

public static class UpdateState {
    public static void MarkNotified(string hash, string version);
    public static bool AlreadyNotified(string hash);
}

public sealed record WindowFrame(int X, int Y, int Width, int Height);
public static class WindowState {
    public static WindowFrame? LoadWindowFrame(string id);
    public static void SaveWindowFrame(string id, WindowFrame frame);   // 600ms debounce
}
```
Autostart writes `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` value
`SigmaShakeDesktop = "<exe>"` and persists pref to
`~/.sigmashake/desktop-prefs.json` (`{autostart, autostartNotified}`). DeepLink
writes `HKCU\Software\Classes\sigmashake` (URL Protocol, DefaultIcon `<exe>,0`,
`shell\open\command` = `"<exe>" "%1"`). Use the Registry API, not `reg.exe`.
The autostart/deep-link **`<exe>` is `Environment.ProcessPath`** (the native
desktop exe), NOT ssg.

Install checks (slice W5, framework parity cells). Each one is best-effort and has a
seam for a test:
- `DuplicateInstallDetector` finds other installs (per-user and per-machine installer
  entries of the registry, Store packages, program folders, a stray `ssg.exe` on the
  PATH). It reports with one notification, deduped by the digest of the list in
  `~/.sigmashake/duplicate-install.json`. It never changes another install.
- `ReadOnlyVolumeGuard` refuses to start from a read-only volume
  (`GetVolumeInformation`, `FILE_READ_ONLY_VOLUME`) before the single-instance lock.
  `SSG_ALLOW_READONLY_VOLUME=1` skips it. A packaged install is never blocked.
- `PathRegistration` keeps `<install>\binaries` on the User PATH (`HKCU\Environment`,
  value `Path`, type kept, `WM_SETTINGCHANGE` broadcast). The flags `--register-path`,
  `--unregister-path` and `--path-status` run headless. The Store lane only reports
  the execution alias. The consent is `~/.sigmashake/path-registration.json`.
- `GovernedFolders` keeps the folder that the user chose. The Store lane uses
  `StorageApplicationPermissions.FutureAccessList`. The direct lane uses the path.
  The tray row `change-governed-folder` shows in the Store lane.

### 3.4 Rpc DTOs (camelCase JSON — the web views depend on exact shape)

```csharp
namespace SigmaShake.Desktop.Rpc;

// Serialized as {status, stage?, message?, percent?, bytes?, total?}
public sealed class SetupStatus {
    public string Status = "";                  // resolving|starting-daemon|downloading-ssg|ready|error
    public string? Stage;                       // ssg-not-found|daemon-spawn-failed|daemon-failed|window-failed
    public string? Message;
    public int? Percent; public long? Bytes; public long? Total;
}
public sealed class WizardStateDto { public string? Profile; public string? Agent; public bool? AuthCompleted; public bool SetupCompleted; }
public sealed class AgentMetaDto { public string Id=""; public string DisplayName=""; public string Vendor="";
    public string Tagline=""; public string Accent=""; public string Glyph=""; public bool? Recommended;
    public bool Detected; public bool Healthy; }
// + HubRulesetDto, WizardInitPlan, WizardPlanFileOp, WizardPlanAdapterOp, WizardDiff* mirroring rpc-types.ts.
```
Use a `JsonSerializerOptions` with `PropertyNamingPolicy = CamelCase` and
`DefaultIgnoreCondition = WhenWritingNull` for all bridge serialization.

### 3.5 Ui

```csharp
namespace SigmaShake.Desktop.Ui;

public abstract class TrayMenuItem { }                    // Menus.cs
public sealed class TrayDivider : TrayMenuItem { }
public sealed class TrayButton : TrayMenuItem { public string Label=""; public string? Action; public bool Enabled=true; }
public sealed record TrayMenuState(string Version, (string? Version)? Update, bool? AutostartEnabled);
public static class Menus {
    public static List<TrayMenuItem> BuildTrayMenu(TrayMenuState state);  // ASCII labels only
    public static readonly string[] KnownActions;                        // mirror menus.ts KNOWN_ACTIONS (win subset)
    public static string PlanMainWindow(bool hasWindow, string path);    // "create"|"navigate"|"focus"
}

public sealed class ViewBridge {                          // ViewBridge.cs — see §4
    public ViewBridge(WebView2 web, string window = "setup");   // window = contract label ("setup" | "wizard")
    public void Register(string method, Func<JsonElement, Task<object?>> handler);
    public void SendEvent(SsfwEvent evt, ISsfwValue payload);   // v1 event envelope
    public void SendSetupStatus(SetupStatus status);            // setupStatus event
    public void Attach();   // wires WebMessageReceived
}

public sealed class TrayController {                       // owns NotifyIcon
    public TrayController(Action<string?> onAction);
    public void Refresh(TrayMenuState state);
    public void SetTooltip(string text);
    public void Dispose();
}
public static class Toasts { public static void ShowNotification(string title, string body); }
public static class Dialogs {
    public static void ShowAbout();
    public static (bool ok, string? path, string? reason) PickDirectory(string startDir, string title);
}
```
`DesktopApp` (root namespace) is the orchestrator the tray, windows, and RPC
handlers call back into. It exposes the action dispatcher and window helpers:
```csharp
namespace SigmaShake.Desktop;
public sealed class DesktopApp : System.Windows.Forms.ApplicationContext {
    public DesktopApp();                          // ctor wires tray, fences, starts sequence
    public void HandleAppAction(string? action);  // open/workspace/plugins/reload/wizard/feedback/logs/site/docs/about/apply-update/autostart-toggle/quit/...
    public void ShowMainWindow(string path = "");
    public void ShowWizardWindow();
    public int? DashboardPort { get; }            // for RPC handlers that POST to the daemon
}
```

### 3.6 Update

```csharp
namespace SigmaShake.Desktop.Update;
public sealed class Updater {
    public Updater(Func<int?> dashboardPort, Action onUpdateReadyChanged);
    public void Start();                          // 15-min foreground + 4-h background poll
    public bool UpdateReadyToApply { get; }
    public string? PendingVersion { get; }
    public Task ApplyPendingUpdateAsync();
    public void Stop();
}
```

---

## 4. RPC bridge wire protocol (WebView2 ⇄ host)

The setup + wizard views talk to the host through the `desktopview` module that
`sigmashake-framework` generates (`generated/ts/desktopview.generated.ts`). The
bundler aliases the `desktopview` import of the shared views to that module. The
transport is WebView2 web messages. The envelopes are the v1 envelopes of the
framework (ADR 0004, section 8):

- **Request** (web -> host): the request envelope as a STRING, posted with
  `window.chrome.webview.postMessage(text)`.
- **Response** (host -> web): the v1 response envelope, sent with
  `CoreWebView2.PostWebMessageAsJson(json)`.
- **Event** (host -> web): `{ "v":1, "event":"<name>", "payload":{...} }`, built by
  `SsfwEvents` with the generated `SsfwEventEmitter`. It goes to
  `handlers.messages.<name>(payload)`.

The usage from the views is:
```js
import DesktopBridge, { DesktopView } from "desktopview";
const rpc = DesktopView.defineRPC({ maxRequestTime, handlers: { requests:{}, messages:{ setupStatus(p){...} } } });
const view = new DesktopBridge.DesktopView({ rpc });
await view.rpc.request.someMethod(params);   // returns Promise, resolves with result
```
A web message that is not a string is not a request. `ViewBridge` drops it. The
old `rpc-request` / `rpc-response` / `rpc-message` objects are gone.

Host side: `SetupWindow`/`WizardWindow` construct a `ViewBridge`, `Register(...)`
each method name to an async handler (the RPC handler classes), and `Attach()`.
For the setup status push, `DesktopApp.EmitSetupStatus(status)` calls
`setupWindow.Bridge.SendSetupStatus(status)`. `SsfwEvents` clips the text fields to
the limits of the contract (`message`: 4000 code points), so a long message is
never dropped.

The web root is mapped via `CoreWebView2.SetVirtualHostNameToFolderMapping(
"app.sigmashake.local", AppContext.BaseDirectory, Allow)` so BOTH `views/` and
`assets/` are reachable. Navigate the setup window to
`https://app.sigmashake.local/views/setup/index.html` and the wizard to
`https://app.sigmashake.local/views/wizard/index.html`. From those pages, the
bundled `index.js` loads from the same origin and brand icons resolve as
`/assets/...`. No `AddScriptToExecuteOnDocumentCreatedAsync` is needed.

`ViewBridge` implements `SigmaShake.Desktop.Rpc.IRpcRegistrar`
(`void Register(string method, Func<JsonElement, Task<object?>> handler)`) so the
RPC handler classes depend only on that interface, not on WinForms. The window
classes construct the handler (`new SetupRpcHandler(ISetupHost)` /
`new WizardRpcHandler(IWizardHost)`) and call `handler.Register(bridge)`.
`DesktopApp` implements `ISetupHost` + `IWizardHost`.

### 4.1 Generated framework channel (sigmashake-framework, v1)

The shell compiles the generated C# bindings of `sigmashake-framework`
(`generated/csharp/Ssfw.Contract.cs`, `Ssfw.Live.cs`) as linked files
(`Link="Ssfw\..."` in `SigmaShake.Desktop.csproj`). Do not edit them. Obfuscar
skips the `Ssfw` namespace (`obfuscar.xml`).

| File | Role |
|---|---|
| `Rpc/SsfwHost.cs` | `ISsfwHost`. Each method calls the handler that `SetupRpcHandler` / `WizardRpcHandler` / `DashboardBridge` registered under the camelCase name. It maps `getStartupStatus`, `getAgentToggles` and the params of `setAgentToggles` to the contract shape. It does not implement `ISsfwUnsupportedHost`: the ACL denies the methods that the contract marks none on win. `setWindowOpacity`, `desktopHostInfo`, `getPendingNavigation`, `saveBlobDownload` and `setTermsAccepted` are plain methods: they become the implementation when the contract flips the cells. |
| `Rpc/DashboardBridge.cs` | The `main` window: `setWindowOpacity`, `desktopHostInfo`, `saveBlobDownload` (`Rpc/BlobDownload.cs`: save dialog, strict base64, 16 MiB limit, atomic write), `getHostLane` (`{os, lane}`, the same two values as the self check). The store entitlement and purchase methods (`getStoreState`, `purchasePro`, `restore`) are removed: they have no handler and the bridge answers `unknown_method`. A string v1 request is the only message shape. |
| `Rpc/TermsSession.cs` | The consent to the Apache-2.0 terms in one run. `setTermsAccepted` and `acceptTerms` of `runInstall` save it to `wizard.json` (read back, fail closed). `runInstall` without a consent refuses natively, before `ssg init` runs. |
| `Rpc/PendingNavigation.cs` | The URL that the host queued for the setup view (`getPendingNavigation`, event `navigate`). No flow of the shell queues a URL today: the shell opens the dashboard in its own window. |
| `Rpc/AgentToggles.cs` | The catalog, resolve, validate, merge and atomic save of `agent-toggles.json`. |
| `Core/ParitySelfCheck.cs` | `--parity-selfcheck [--json]`: the self report of seven store-compliance rows, the same rows as the Linux and macOS shells. Only observed facts give `pass`. |
| `Update/RollbackFlow.cs` | The tray form of `--rollback`. |
| `Rpc/SsfwGateway.cs` | The one door to `SsfwDispatcher`. It builds the context (window label from the host, origin from `e.Source`, OS `win`, lane `msix` or `direct`, and the live serve port from `LiveDashboardPort`). The `main` window matches exactly `http://127.0.0.1:<livePort>`. An unknown port is 0 and matches nothing. |
| `Rpc/SsfwEvents.cs` | The host events as v1 event envelopes. It maps `SetupStatus` to the payload of the contract, clips the text fields, and asks the generated `SsfwEventEmitter` for the envelope (with the live port). Win sends `setupStatus` to the setup window. The tray and the toasts show the other events natively. |
| `Core/ViewRecovery.cs`, `Ui/DashboardWindow.cs` | Shell policy G1. `CoreWebView2.ProcessFailed`: the render kinds reload with the backoff of `SsfwShell.RecoveryDecision`. A browser process exit builds a new WebView2 control (`DesktopWindow.RecreateWebAsync`). After the cap, the window shows the generated page `web-content-crashed`. `ssg serve` is never restarted. |
| `Core/EngineFloor.cs` | Shell policy G2. The WebView2 Runtime version (`GetAvailableBrowserVersionString`, cross-checked with `CompareBrowserVersions`) against the generated floor. Below the floor: a warning dialog, and the app keeps running. `--status` and `--parity-selfcheck` have the `engine` record (`engineFloor`, `engineVersion`, `engineStatus`, `engineOk`). The generated page probe runs once after the first dashboard load. |
| `Core/WakeRefresh.cs`, `DesktopApp.cs` | Shell policy G7. `SystemEvents.PowerModeChanged` (Resume): a health check of `ssg serve`, then a reload of the view only. No serve restart. |
| `Core/NativePage.cs` | Shell policy G8. A failed navigation to the live origin shows the generated `serve-down` page. Its Reload link is turned into a navigation with the token. |
| `Ui/ViewBridge.cs` | A STRING web message is a v1 envelope. The reply goes back with `PostWebMessageAsJson` (ADR 0004, section 8). It drops any other message. `SendEvent` / `SendSetupStatus` post the event envelopes. |
| `Program.cs` | `--ssfw-selfcheck` prints one JSON line (`SelfCheckLineAsync`). Exit 0 when `ok`, else 1. It runs before any WinForms init, and before every other headless flag. |

The legacy `rpc-request` channel and `SsfwGateway.Gate` are removed: the bundled views send v1 only.

No channel stays outside the dispatcher (D-BRIDGE). The Store `mas` web message, its
page polyfill, the `setWindowOpacity` web message and the injected glass-state window object are removed. The page
uses `getHostLane`, `setWindowOpacity` and `desktopHostInfo`. The static document-start seed
of `window.__SSG_MAS__` (shim SH-1) is removed with the purchase code: the shell injects no script.

---

## 5. Behavioral spec — native WinForms port

| C# module | Reference | Notes |
|---|---|---|
| `Core/Paths.cs` | the Electrobun `paths` module | identical resolution order |
| `Core/Logging.cs` | logLine() in index.ts/daemon.ts | UTC date filename |
| `Core/SsgPath.cs` | the Electrobun `ssg-path` module + `ssg-path-core.ts` | drop MAS; prefer `BaseDirectory\binaries\ssg-hookw.exe`, then `ssg.exe` |
| `Core/TokenReader.cs` | the Electrobun `token` module | mtime cache; JSON {token} or legacy raw |
| `Core/DashboardToken.cs` | the Electrobun `dashboard-token` module | idempotent ?token= append |
| `Core/SpawnDiagnostics.cs` | the Electrobun `spawn-diagnostics` module | Windows Defender/quarantine hint |
| `Daemon/DaemonManager.cs` | `sigmashake-gov/go/` daemon lifecycle | scan/adopt/reap/spawn/stop |
| `Daemon/ProcQuery.cs` | `sigmashake-gov/go/internal/procsweep/procsweep.go` + `go/internal/config/config.go` | WMI Win32_Process |
| `Daemon/JobObject.cs` | the Electrobun `win-job` module | CreateJobObject + KILL_ON_JOB_CLOSE |
| `Integration/SingleInstance.cs` | the Electrobun `single-instance` module | lockfile + PID-reuse guard |
| `Integration/Autostart.cs` | the Electrobun `autostart` module (win branch) | HKCU Run + prefs json |
| `Integration/DeepLink.cs` | the Electrobun `deep-link` module (win branch) | HKCU Classes |
| `Integration/FileAssociation.cs` | the Electrobun `file-association` module (win branch) | best-effort |
| `Integration/WizardState.cs` | the Electrobun `wizard-state` module | atomic write |
| `Integration/UpdateState.cs` | the Electrobun `update-state` module | toast dedup |
| `Integration/WindowState.cs` | the Electrobun `window-state` module | debounce 600ms |
| `Ui/Menus.cs` | the Electrobun `menus` module | ASCII labels; win KNOWN_ACTIONS subset (drop mac roles) |
| `Ui/TrayController.cs` | setupTray()/refreshTrayMenu() in index.ts | NotifyIcon + ContextMenuStrip |
| `Ui/DashboardWindow.cs`+`SetupWindow.cs`+`WizardWindow.cs` | showMainWindow/showSetupWindow/showWizardWindow | WebView2 forms |
| `DesktopApp.cs` | index.ts top-level + runStartupSequence() | orchestrator |
| `Program.cs` | index.ts bottom (single-instance, fences) | STAThread |
| `Rpc/SetupRpcHandler.cs` | setupRPC in index.ts | retryStartup/openStartupLog/getStartupStatus/getAppInfo |
| `Rpc/WizardRpcHandler.cs` + `SsgCli.cs` | wizardRPC + ssg shell helpers in index.ts | listAgents/getInitPlan/runInstall/auth/hub/pickDirectory |
| `Models/AgentMeta.cs` | the Electrobun `agent-meta` module | static catalog |
| `Update/Updater.cs` | updater section of index.ts | **see §6 — different transport** |
| `views/setup/*` | `shared/desktop-views/setup/` | **generated** by `scripts/bundle-views.ts` (Bun.build, alias `desktopview`→`sigmashake-framework/generated/ts/desktopview.generated.ts`); css copied verbatim, html copied with a same-origin CSP meta tag (`VIEW_CSP`); git-ignored |
| `views/wizard/*` | `shared/desktop-views/wizard/` | **generated** by `scripts/bundle-views.ts` (Bun.build, alias `desktopview`→`sigmashake-framework/generated/ts/desktopview.generated.ts`); css copied verbatim, html copied with a same-origin CSP meta tag (`VIEW_CSP`); git-ignored |

### Startup sequence (DesktopApp), mirroring runStartupSequence():
1. emit `resolving` → `SsgPath.ResolveSsgBinary()`; null ⇒ error `ssg-not-found`.
2. emit `starting-daemon` → `await daemon.StartAsync(...)`; catch
   `SpawnFailedException` ⇒ `daemon-spawn-failed`, `StaleUnreapableException` ⇒
   `daemon-failed` (use its Diagnostic), else `daemon-failed`.
3. `Autostart.EnsureFirstRun()` (first-run toast), `DeepLink.EnsureRegistered()`,
   `FileAssociation.EnsureRegistered()` — each fenced/logged.
4. emit `ready`; set updater's dashboard port.
5. if `!WizardState.IsComplete()` ⇒ `ShowWizardWindow()` else `ShowMainWindow()` +
   flush pending file opens. Catch window-ctor failures ⇒ `window-failed`.
6. after 400ms, close the setup window.

### Action dispatcher (HandleAppAction) — win subset of menus.ts KNOWN_ACTIONS:
`open, workspace, plugins, reload, wizard, feedback, logs, site, docs, about,
apply-update, autostart-toggle, quit`. (Drop the mac-only window roles
new-window/close-window/minimize/zoom/toggle-devtools unless trivially mapped;
`reload` reloads the dashboard webview; `logs` opens today's log via
`Process.Start` shell-execute; `site`/`docs` open the browser.)

### Deep links / file opens on Windows
Windows delivers `sigmashake://…` and `.rules` file double-clicks as **argv on a
fresh process launch** (the HKCU registrations point the verb at `"<exe>" "%1"`).
Because we're single-instance, a second launch must forward its argv to the
running instance and exit. Implement a lightweight IPC: the running instance
listens on a named pipe `\\.\pipe\sigmashake-desktop`; a second launch that
fails to Acquire() the lock connects to the pipe, writes its argv, and exits. The
primary routes `.rules` paths to
`/plugins/workspace/?openFile=<enc>` and bare `sigmashake://` to the dashboard
(mirrors handleOpenUrl/flushPendingFileOpens). If the pipe forward fails, just
exit (best-effort, never spawn a duplicate supervisor). A bare `sigmashake://` link that
arrives while setup or the wizard is active is queued in `PendingNavigation`
(`HandOffNavigationToSetup`). The first dashboard window that opens takes it
(`ShowMainWindowCore`), and a setup view takes it with `getPendingNavigation`.

---

## 6. Updater (installer-based GitHub Releases checker)

The native Windows updater is a **GitHub Releases installer checker**, not a delta-patch
updater:

- Poll `https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest.json` (a pointer
  file) shaped:
  `{ "version":"0.1.0", "url":"https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v0.1.0/SigmaShakeDesktop-Setup-0.1.0.exe", "sha256":"…", "notes":"…", "notice":{ "id":"…", "text":"…", "url":"…" } }`.
  The Ed25519 signature of the manifest lives at
  `https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest-<version>.sig.json`.
  The updater checks it before it reads any field, the `notice` field included.
- The installer URL must be `https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v…`
  or `https://github.com/sigmashakeinc/sigmashake/releases/download/updates/…`.
  GitHub answers a release download with a redirect. The updater follows at most five
  redirects by hand. Each hop must be https on the default port, without user info, on
  `github.com`, or on a host that ends in `.githubusercontent.com`.
- `notice`: after the signature check, the updater shows the notice once per `notice.id`
  (toast, id saved in `UpdateState`). The same text is built in (`OssNotice`) and shows once
  on the first run after the update, also in the Store lane.
- If `version > AppInfo.Version` (semver compare), set `UpdateReadyToApply`,
  fire a one-shot balloon (deduped by version via `UpdateState`), POST
  `/api/notify-desktop-update {hash,version}` to the daemon (so the in-app banner
  SSE fires — same endpoint index.ts uses), and refresh the tray ("Update vX
  ready - Restart to apply").
- `ApplyPendingUpdateAsync()`: download the installer to `%TEMP%`, verify SHA-256
  (fail-closed without a 64-hex digest), refuse a file that `WinVerifyTrust` does not accept
  (`AuthenticodeVerifier`: Certificate Table plus the signature), `Process.Start` it (interactive;
  or `/S` silent per the NSIS convention), then quit the app so the installer
  can replace files.
- Cadence identical to index.ts: first check after 5s, background every 4h,
  foreground every 15min while the dashboard window is open. Guard re-entrancy.
- Until the publish side ships `latest.json`, the checker simply logs "no update"
  on 404 — ship INERT and safe, never blocking. Document this clearly.

This is a **bounded, documented divergence** — note it in README + RUNBOOK.

---

## 6.5 No purchase, no license

SigmaShake Desktop is open source (Apache-2.0) and free. The shell has no purchase code,
no entitlement check and no license gate (operator decision 2026-12-19).

- `StartupController` never emits `license-required`. `DaemonManager` never reads a license file.
- `getInitialAuthState` always answers `authed-with-sub`, so the setup view goes straight on.
- The subscribe method `openSubscribeUrl` is removed. It has no handler and opens nothing.
- `UrlPolicy.TryNormalizeTrustedBrowserTarget` refuses the retired hosts `billing.sigmashake.com`, `accounts.sigmashake.com` and `hub.sigmashake.com` and every subdomain of them. Other `sigmashake.com` hosts stay allowed.
- The store entitlement methods `getStoreState`, `purchasePro` and `restore` are removed. They have no handler in any lane.
- `SsgPath.SsgEnv()` still adds `SSG_MAS=1` in the packaged (MSIX) lane. That env name is part of the shared
  engine contract. The Store lane has no other difference.
- The tray menu has no license, account or delete-account row.

---

## 7. Bounded simplifications (document each as a `// TODO(parity):` + README note)

- **Agent-toggles configure step** (wizard `getAgentToggles`/`setAgentToggles`):
  no longer a simplification. `Rpc/AgentToggles.cs` ports the gov HOOK/MCP catalog and the
  save path of `agent-toggles.json` (the Linux and macOS shells have the same rules). A
  bad file gives `fallbackUsed` on read, so the wizard still renders.
- **Updater apply** is installer-based, not in-place delta (see §6).
- **Metering, dock badge, native-ext, login-item, application menu** are
  macOS-only in the original — omit entirely (no Windows behavior).

Everything else must be a faithful functional port.

---

## 8. Build & run

```
# requires .NET 8 SDK + WebView2 Evergreen runtime (preinstalled on Win11)
dotnet restore SigmaShakeDesktop.sln
dotnet build -c Release SigmaShakeDesktop.sln
dotnet run --project src/SigmaShake.Desktop        # dev run (needs ssg on PATH or SSG_BIN)
dotnet test                                        # pure-logic unit tests
pwsh build/publish.ps1                             # win-x64 self-contained single-file
```
The published exe expects ssg bundled as private `binaries\ssg-hookw.exe` and
terminal `binaries\ssg.exe`
next to it, on PATH, in `~/.sigmashake/bin`, or via `%SSG_BIN%`.
