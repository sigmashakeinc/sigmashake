using System.Text.Json;
using System.Xml.Linq;
using Microsoft.Web.WebView2.Core;
using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Ui;
using SigmaShake.Desktop.Update;

namespace SigmaShake.Desktop.Core;

internal static class ParitySelfCheck
{
    internal const string Flag = "--parity-selfcheck";
    internal const string SchemaVersion = "1";

    internal static readonly string[] RowIds =
    {
        "store-self-contained-no-remote-code",
        "store-sandbox-minimal-entitlements",
        "store-autolaunch-consent",
        "store-privacy-permissions-purpose",
        "store-account-deletion-path",
    };

    internal const string Note =
        "store-pro-entitlement-unlimited-evals is not in this payload. No entitlement exists: SigmaShake is free. The row is not a concern of the shell. The rows store-purchase-compliance and store-iap-upgrade-discoverable are retired because the product has no purchase or upgrade path.";

    internal static readonly string[] ForbiddenCapabilities =
    {
        "broadFileSystemAccess", "allowElevation", "unvirtualizedResources", "packageManagement", "localSystemServices",
    };

    internal sealed record Row(string Status, string Evidence);

    internal sealed record Facts(
        string BinaryName,
        string Version,
        bool Packaged,
        string? ManifestXml,
        bool AutostartEntry,
        bool? AutostartConsent,
        string? AutostartError,
        IReadOnlyList<(string Kind, bool FromDashboard, string Decision)> PermissionMatrix,
        EngineCheck? Engine = null);

    private static readonly CoreWebView2PermissionKind[] MatrixKinds =
    {
        CoreWebView2PermissionKind.Notifications,
        CoreWebView2PermissionKind.Microphone,
        CoreWebView2PermissionKind.Camera,
        CoreWebView2PermissionKind.Geolocation,
        CoreWebView2PermissionKind.ClipboardRead,
    };

    internal static Facts Live(
        string? argv0 = null,
        bool? packaged = null,
        string? manifestPath = null,
        Func<AutostartStatus>? autostart = null)
    {
        var isPackaged = packaged ?? AppPackage.IsPackaged;
        string? manifest = null;
        if (isPackaged)
        {
            try
            {
                manifest = File.ReadAllText(manifestPath ?? Path.Combine(AppContext.BaseDirectory, "AppxManifest.xml"));
            }
            catch (Exception)
            {
                manifest = null;
            }
        }

        var entry = false;
        bool? consent = null;
        string? error = null;
        try
        {
            var status = (autostart ?? Autostart.Status)();
            entry = status.Enabled;
            consent = status.Preference;
        }
        catch (Exception e)
        {
            error = e.Message;
        }

        return new Facts(
            Path.GetFileName(argv0 ?? Environment.ProcessPath ?? "SigmaShakeDesktop.exe"),
            AppInfo.Version,
            isPackaged,
            manifest,
            entry,
            consent,
            error,
            PermissionMatrix(),
            EngineFloor.EvaluateLive());
    }

    private static IReadOnlyList<(string Kind, bool FromDashboard, string Decision)> PermissionMatrix()
    {
        var port = PortProbe.DefaultPorts[0];
        var dashboard = new Uri($"http://127.0.0.1:{port}/");
        var foreign = new Uri("https://example.com/");
        var rows = new List<(string, bool, string)>();
        foreach (var kind in MatrixKinds)
        {
            rows.Add((kind.ToString(), true, WebViewPermissionPolicy.Decide(kind, dashboard, port).ToString()));
            rows.Add((kind.ToString(), false, WebViewPermissionPolicy.Decide(kind, foreign, port).ToString()));
        }

        return rows;
    }

    private static Row Unknown(string evidence) => new("unknown", evidence);

    internal static Row RowSelfContained(Facts f)
    {
        var ports = PortProbe.DefaultPorts;
        var viewsInternal = UrlPolicy.IsInternal($"https://{WebHost.VirtualHost}/views/setup/index.html")
            && !UrlPolicy.ShouldOpenExternally($"https://{WebHost.VirtualHost}/views/setup/index.html");
        var updaterPinned = UpdateUrlPolicy.IsAllowedManifestUrl(Updater.LatestUrl);
        var dashboardLoopbackOnly = UrlPolicy.IsInternal($"http://127.0.0.1:{ports[0]}/");
        if (!viewsInternal || !updaterPinned || !dashboardLoopbackOnly)
        {
            return new Row(
                "fail",
                $"a remote-code check failed: setup views internal={viewsInternal}, update manifest pinned={updaterPinned}, dashboard loopback={dashboardLoopbackOnly}.");
        }

        var updater = f.Packaged
            ? "This is a Store package: the updater does not run, and the Store owns the updates."
            : $"The direct lane checks {Updater.LatestUrl} (pinned to github.com and githubusercontent.com, and every update needs an Ed25519 signature and a SHA-256 match).";
        return new Row(
            "pass",
            $"the dashboard loads only from a loopback ssg serve that this app supervises (candidate ports {ports[0]} to {ports[^1]}, all on 127.0.0.1). The setup and wizard views load from the package folder through the virtual host {WebHost.VirtualHost}. {updater} No remote script or code is loaded into the web view.");
    }

    internal static Row RowSandbox(Facts f)
    {
        if (!f.Packaged)
        {
            return Unknown(
                "this process runs unpackaged (the NSIS installer or the portable zip). Capabilities exist only in the MSIX package manifest, and only a process inside the package can read its own. Run the Store build with --parity-selfcheck to get evidence.");
        }

        if (string.IsNullOrWhiteSpace(f.ManifestXml))
        {
            return Unknown("the package manifest AppxManifest.xml could not be read, so the declared capabilities are unverified.");
        }

        List<string> capabilities;
        try
        {
            capabilities = XDocument.Parse(f.ManifestXml).Descendants()
                .Where(e => e.Name.LocalName is "Capability" or "DeviceCapability" && e.Parent?.Name.LocalName == "Capabilities")
                .Select(e => (string?)e.Attribute("Name") ?? "")
                .Where(n => n.Length > 0)
                .ToList();
        }
        catch (System.Xml.XmlException e)
        {
            return Unknown($"the package manifest is not valid XML ({e.Message}), so the declared capabilities are unverified.");
        }

        var forbidden = capabilities.Where(c => ForbiddenCapabilities.Contains(c, StringComparer.OrdinalIgnoreCase)).ToList();
        if (forbidden.Count > 0)
        {
            return new Row("fail", $"the package manifest declares capabilities that the least-privilege set forbids: {string.Join(", ", forbidden)}.");
        }

        var list = capabilities.Count == 0 ? "none" : string.Join(", ", capabilities);
        return capabilities.Contains("runFullTrust", StringComparer.OrdinalIgnoreCase)
            ? new Row(
                "partial",
                $"read the declared capabilities of the package manifest: {list}. None of {string.Join(", ", ForbiddenCapabilities)} is declared. runFullTrust is declared: the shell supervises ssg child processes, so the package is a full-trust desktop app and not an AppContainer sandbox.")
            : new Row("pass", $"read the declared capabilities of the package manifest: {list}. None of {string.Join(", ", ForbiddenCapabilities)} is declared.");
    }

    internal static Row RowAutolaunch(Facts f)
    {
        if (f.AutostartError is not null)
        {
            return Unknown($"the autostart state could not be read ({f.AutostartError}), so the consent is unverified.");
        }

        var evidence =
            $"autostart is consent-gated by construction: Autostart.SetEnabled runs only from an explicit user choice (the wizard toggle, default off, or the tray row), and EnsureFirstRun never enables it. Observed now (read-only: a registry read and a prefs read, nothing written): HKCU Run entry present={f.AutostartEntry}, recorded consent={(f.AutostartConsent is null ? "none" : f.AutostartConsent.ToString())}.";
        return f.AutostartEntry && f.AutostartConsent != true
            ? new Row("fail", evidence + " The entry has no recorded consent.")
            : new Row("pass", evidence);
    }

    private static readonly string[] RemovedCommerceActions = { "license", "account", "delete-account" };

    private static List<string> CommerceRowsFound()
    {
        var found = new List<string>();
        foreach (var storeLane in new[] { false, true })
        {
            var menu = Menus.BuildTrayMenu(new TrayMenuState("0", null, null, StoreLane: storeLane)).OfType<TrayButton>();
            foreach (var row in menu.Where(b => RemovedCommerceActions.Contains(b.Action)))
            {
                found.Add($"{row.Action} in the {(storeLane ? "Store" : "direct")} lane");
            }
        }

        return found;
    }

    internal static Row RowPrivacy(Facts f)
    {
        var unsafeAllow = f.PermissionMatrix
            .Where(m => m.Decision == nameof(CoreWebView2PermissionState.Allow)
                && (!m.FromDashboard || m.Kind is nameof(CoreWebView2PermissionKind.Camera) or nameof(CoreWebView2PermissionKind.Geolocation) or nameof(CoreWebView2PermissionKind.ClipboardRead)))
            .Select(m => $"{m.Kind} from {(m.FromDashboard ? "the dashboard" : "a foreign origin")}")
            .ToList();
        if (unsafeAllow.Count > 0)
        {
            return new Row("fail", $"the permission policy of the web view allows: {string.Join(", ", unsafeAllow)}.");
        }

        var observed = string.Join(
            ", ",
            f.PermissionMatrix.Where(m => m.FromDashboard).Select(m => $"{m.Kind}={m.Decision}"));
        return new Row(
            "partial",
            $"headless half proven: WebViewPermissionPolicy (the code that the dashboard window calls) returned, for the dashboard origin, {observed}. A request from a foreign origin got no Allow for any kind of the matrix. NOT observed: the live WebView2 permission prompt and its purpose text, which exist only in a running window.");
    }

    internal static Row RowAccountDeletion(Facts f)
    {
        var found = CommerceRowsFound();
        if (found.Count > 0)
        {
            return new Row("fail", $"expected no account row in the tray menu: {string.Join("; ", found)}.");
        }

        return new Row(
            "pass",
            "this shell creates no account and holds no account data, so no account deletion path is needed. Observed now: the tray menu has no account or delete-account row in either lane.");
    }

    internal static Dictionary<string, Row> Rows(Facts f) => new()
    {
        [RowIds[0]] = RowSelfContained(f),
        [RowIds[1]] = RowSandbox(f),
        [RowIds[2]] = RowAutolaunch(f),
        [RowIds[3]] = RowPrivacy(f),
        [RowIds[4]] = RowAccountDeletion(f),
    };

    internal static object Payload(
        string binaryName,
        string version,
        bool packaged,
        IReadOnlyDictionary<string, Row> rows,
        object? engine = null) => new
    {
        schemaVersion = SchemaVersion,
        binary = new { name = binaryName, version, os = "windows" },
        runtime = new { packaged, lane = packaged ? "msix" : "direct" },
        engine,
        rows,
        note = Note,
    };

    internal static string Document(Facts f) =>
        JsonSerializer.Serialize(Payload(f.BinaryName, f.Version, f.Packaged, Rows(f), f.Engine?.Health), Indented);

    private static readonly JsonSerializerOptions Indented = new(Rpc.Json.Options)
    {
        WriteIndented = true,
        Encoder = System.Text.Encodings.Web.JavaScriptEncoder.UnsafeRelaxedJsonEscaping,
    };

    internal static string FallbackDocument(string binaryName, string version, string reason) =>
        JsonSerializer.Serialize(
            Payload(binaryName, version, false, RowIds.ToDictionary(id => id, _ => Unknown(reason))),
            Indented);

    internal static int Run(TextWriter output, TextWriter error, Func<string?, Facts>? facts = null, string? argv0 = null)
    {
        var name = Path.GetFileName(argv0 ?? Environment.ProcessPath ?? "SigmaShakeDesktop.exe");
        try
        {
            output.WriteLine(Document((facts ?? (a => Live(a)))(argv0)));
            output.Flush();
            return 0;
        }
        catch (Exception e)
        {
            error.WriteLine($"parity self check failed: {e.Message}");
            output.WriteLine(FallbackDocument(name, AppInfo.Version, $"internal error during the self check: {e.GetType().Name}"));
            output.Flush();
            return 1;
        }
    }
}
