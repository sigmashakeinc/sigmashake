using System;
using System.IO;
using System.Net.Http;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using System.Text.Json.Serialization;
using System.Threading;
using System.Threading.Tasks;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Ui;

using Timer = System.Threading.Timer;

namespace SigmaShake.Desktop.Update;

public sealed class Updater
{
    private static readonly TimeSpan BackgroundInterval = TimeSpan.FromHours(4);

    private static readonly TimeSpan ForegroundInterval = TimeSpan.FromMinutes(15);

    private static readonly TimeSpan InitialDelay = TimeSpan.FromSeconds(5);

    internal const string LatestUrl = "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest.json";

    private const int MaxRedirects = 5;

    private readonly HttpClient _http;

    private readonly Action<string> _launchInstaller;

    private readonly Func<string, bool> _installerHasCertificateTable;

    private readonly ManifestGate _manifestGate;

    private readonly Action<string, string> _showNoticeToast;

    private static readonly JsonSerializerOptions JsonOptions = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.CamelCase,
        PropertyNameCaseInsensitive = true,
        DefaultIgnoreCondition = JsonIgnoreCondition.WhenWritingNull,
    };

    private readonly Func<int?> _dashboardPort;
    private readonly Action _onUpdateReadyChanged;

    private Timer? _initialTimer;
    private Timer? _backgroundTimer;
    private Timer? _foregroundTimer;

    private int _checkInFlight;
    private volatile bool _disposed;

    private volatile string? _pendingVersion;
    private volatile string? _pendingUrl;
    private volatile string? _pendingHash;

    public Updater(
        Func<int?> dashboardPort,
        Action onUpdateReadyChanged,
        System.Net.Http.HttpMessageHandler? handler = null,
        Action<string>? launchInstaller = null,
        Func<string, bool>? installerHasCertificateTable = null,
        ManifestGate? manifestGate = null,
        Action<string, string>? showNoticeToast = null)
    {
        _showNoticeToast = showNoticeToast ?? Toasts.ShowNotification;
        _dashboardPort = dashboardPort ?? throw new ArgumentNullException(nameof(dashboardPort));
        _onUpdateReadyChanged = onUpdateReadyChanged ?? throw new ArgumentNullException(nameof(onUpdateReadyChanged));
        _manifestGate = manifestGate ??
            UpdateManifestSignature.CreateGate(UpdateSigningKey.PublicKeySpkiHex);

        _http = handler is null ? CreateHttpClient() : CreateHttpClient(handler);

        _installerHasCertificateTable = installerHasCertificateTable ?? AuthenticodeVerifier.IsInstallerTrusted;

        _launchInstaller = launchInstaller ?? (p =>
            System.Diagnostics.Process.Start(new System.Diagnostics.ProcessStartInfo
            {
                FileName = p,
                UseShellExecute = true,
            }));
    }

    public bool UpdateReadyToApply { get; private set; }

    public string? PendingVersion => _pendingVersion;

    public event Action? QuitRequested;

    public void Start()
    {
        if (_disposed) return;

        _initialTimer = new Timer(
            _ => FireCheck("initial"),
            null,
            InitialDelay,
            Timeout.InfiniteTimeSpan);

        _backgroundTimer = new Timer(
            _ => FireCheck("interval"),
            null,
            BackgroundInterval,
            BackgroundInterval);

        _foregroundTimer = new Timer(
            _ =>
            {
                if (_dashboardPort() == null) return;
                FireCheck("foreground");
            },
            null,
            ForegroundInterval,
            ForegroundInterval);
    }

    public void Stop()
    {
        _disposed = true;
        _initialTimer?.Dispose();
        _backgroundTimer?.Dispose();
        _foregroundTimer?.Dispose();
        _initialTimer = null;
        _backgroundTimer = null;
        _foregroundTimer = null;
    }

    private void FireCheck(string source)
    {
        _ = Task.Run(async () =>
        {
            try
            {
                await CheckForUpdateAsync().ConfigureAwait(false);
            }
            catch (Exception e)
            {
                Log($"updater: {source} check threw: {e}");
            }
        });
    }

    public async Task CheckForUpdateAsync()
    {
        if (Interlocked.CompareExchange(ref _checkInFlight, 1, 0) != 0)
        {
            Log("updater: check already in flight, skipping");
            return;
        }
        try
        {
            Log("updater: checking for update");
            Telemetry.Shared.Emit(TelemetryEvent.UpdateCheck, daemonHealthy: _dashboardPort() is not null);

            LatestInfo? latest;
            try
            {
                latest = await FetchLatestAsync().ConfigureAwait(false);
            }
            catch (Exception e)
            {
                Log($"updater: check error: {e.Message}");
                return;
            }

            if (latest == null)
            {
                Log("updater: no update (latest.json absent)");
                return;
            }

            var version = (latest.Version ?? "").Trim();
            var url = (latest.Url ?? "").Trim();
            var sha256 = (latest.Sha256 ?? "").Trim();

            if (version.Length > 0)
            {
                ShowManifestNotice(latest.Notice);
            }

            if (version.Length == 0 || url.Length == 0)
            {
                Log("updater: no update (latest.json missing version/url)");
                return;
            }

            if (!UpdateUrlPolicy.IsAllowedInstallerUrl(url))
            {
                Log("updater: REFUSING latest.json: installer url is outside the pinned download host/path");
                SecurityEvents.Log("update_verify_failed", "high", ("reason", "installer_url_not_pinned"));
                return;
            }

            var current = AppInfo.Version;
            if (!IsNewer(version, current))
            {
                Log($"updater: no update (latest={version} current={current})");
                return;
            }

            var hash = sha256.Length > 0 ? sha256 : version;
            var isNewVersion = !string.Equals(hash, _pendingHash, StringComparison.Ordinal);

            _pendingHash = hash;
            _pendingVersion = version;
            _pendingUrl = url;

            if (!UpdateReadyToApply || isNewVersion)
            {
                UpdateReadyToApply = true;
                Log($"updater: ready to apply (hash={ShortHash(hash)} version={version})");
                SafeNotifyTray();
            }

            NotifyUpdateReady(hash, version);

            _ = NotifyDesktopUpdateAsync(hash, version);
        }
        catch (Exception e)
        {
            Log($"updater: check threw: {e}");
        }
        finally
        {
            Interlocked.Exchange(ref _checkInFlight, 0);
        }
    }

    public async Task ApplyPendingUpdateAsync()
    {
        if (!UpdateReadyToApply)
        {
            Log("updater: applyPendingUpdate called with no pending update");
            return;
        }

        var url = _pendingUrl;
        var version = _pendingVersion ?? "";
        var expectedSha = _pendingHash;
        if (string.IsNullOrEmpty(url))
        {
            Log("updater: REFUSING TO APPLY — no installer url");
            return;
        }

        if (!UpdateUrlPolicy.IsAllowedInstallerUrl(url))
        {
            Log("updater: REFUSING TO APPLY — installer url is outside the pinned download host/path");
            return;
        }

        Log($"updater: downloading installer (version={version})");

        string installerPath;
        try
        {
            installerPath = await DownloadInstallerAsync(url!, version).ConfigureAwait(false);
        }
        catch (Exception e)
        {
            Log($"updater: installer download failed: {e}");
            return;
        }

        if (LooksLikeSha256(expectedSha))
        {
            string actual;
            try
            {
                actual = await ComputeSha256Async(installerPath).ConfigureAwait(false);
            }
            catch (Exception e)
            {
                Log($"updater: sha256 of installer failed: {e}");
                TryDelete(installerPath);
                return;
            }

            if (!string.Equals(actual, expectedSha, StringComparison.OrdinalIgnoreCase))
            {
                Log($"updater: REFUSING TO APPLY — sha256 mismatch (expected={ShortHash(expectedSha!)} actual={ShortHash(actual)})");
                SecurityEvents.Log("update_verify_failed", "high", ("reason", "sha256_mismatch"));
                TryDelete(installerPath);
                return;
            }
            Log("updater: installer sha256 verified");
        }
        else
        {
            Log("updater: REFUSING TO APPLY — latest.json carries no sha256");
            SecurityEvents.Log("update_verify_failed", "high", ("reason", "sha256_absent"));
            TryDelete(installerPath);
            return;
        }

        if (!_installerHasCertificateTable(installerPath))
        {
            Log("updater: REFUSING TO APPLY — installer has no valid Authenticode signature");
            SecurityEvents.Log("update_verify_failed", "high", ("reason", "authenticode_invalid"));
            TryDelete(installerPath);
            return;
        }

        var exePath = Environment.ProcessPath;
        if (!string.IsNullOrEmpty(exePath) &&
            string.Equals(Path.GetFileName(exePath), "SigmaShakeDesktop.exe", StringComparison.OrdinalIgnoreCase))
        {
            if (Rollback.TryRetainCurrentBinary(exePath, AppInfo.Version, out var retainError))
            {
                Log($"updater: rollback point retained (previousVersion={AppInfo.Version})");
            }
            else
            {
                Log($"updater: rollback retention failed (continuing with update): {retainError}");
            }
        }
        else
        {
            Log("updater: rollback retention skipped — not running as SigmaShakeDesktop.exe");
        }

        Log("updater: launching installer + relaunching");
        try
        {
            _launchInstaller(installerPath);
        }
        catch (Exception e)
        {
            Log($"updater: installer launch threw: {e}");
            return;
        }

        try
        {
            QuitRequested?.Invoke();
        }
        catch (Exception e)
        {
            Log($"updater: QuitRequested handler threw: {e}");
        }
    }

    private async Task<LatestInfo?> FetchLatestAsync()
    {
        using var resp = await GetFollowingAllowedRedirectsAsync(LatestUrl).ConfigureAwait(false);
        if (resp.StatusCode == System.Net.HttpStatusCode.NotFound)
        {
            return null;
        }
        if (!resp.IsSuccessStatusCode)
        {
            throw new HttpRequestException($"HTTP {(int)resp.StatusCode} from {LatestUrl}");
        }

        var bodyBytes = await resp.Content.ReadAsByteArrayAsync().ConfigureAwait(false);
        if (string.IsNullOrWhiteSpace(Encoding.UTF8.GetString(bodyBytes))) return null;

        var info = JsonSerializer.Deserialize<LatestInfo>(bodyBytes, JsonOptions);
        if (info is null) return null;

        var version = (info.Version ?? "").Trim();
        if (version.Length == 0) return info;

        var refusal = await _manifestGate(bodyBytes, version, FetchOptionalBytesAsync).ConfigureAwait(false);
        if (refusal is not null)
        {
            SecurityEvents.Log("update_verify_failed", "high", ("reason", "manifest_signature"));
            throw new InvalidDataException($"REFUSING latest.json: {refusal}");
        }

        return info;
    }

    private async Task<byte[]?> FetchOptionalBytesAsync(string url)
    {
        using var resp = await GetFollowingAllowedRedirectsAsync(url).ConfigureAwait(false);
        if (resp.StatusCode == System.Net.HttpStatusCode.NotFound) return null;
        resp.EnsureSuccessStatusCode();
        return await resp.Content.ReadAsByteArrayAsync().ConfigureAwait(false);
    }

    private async Task<string> DownloadInstallerAsync(string url, string version)
    {
        var dir = Path.Combine(Path.GetTempPath(), "SigmaShakeDesktopUpdate");
        Directory.CreateDirectory(dir);

        var safeVersion = SanitizeForFile(version);
        var name = safeVersion.Length > 0
            ? $"SigmaShakeDesktop-Setup-{safeVersion}.exe"
            : "SigmaShakeDesktop-Setup.exe";
        var dest = Path.Combine(dir, name);

        using var resp = await GetFollowingAllowedRedirectsAsync(url).ConfigureAwait(false);
        resp.EnsureSuccessStatusCode();

        await using var src = await resp.Content.ReadAsStreamAsync().ConfigureAwait(false);
        await using (var fs = new FileStream(dest, FileMode.Create, FileAccess.Write, FileShare.None, 1 << 16, useAsync: true))
        {
            await src.CopyToAsync(fs).ConfigureAwait(false);
        }
        return dest;
    }

    private async Task<HttpResponseMessage> GetFollowingAllowedRedirectsAsync(string url)
    {
        var current = new Uri(url, UriKind.Absolute);
        for (var hop = 0; hop <= MaxRedirects; hop++)
        {
            var resp = await _http.GetAsync(current, HttpCompletionOption.ResponseHeadersRead).ConfigureAwait(false);
            if (!IsRedirect(resp.StatusCode))
            {
                return resp;
            }

            var location = resp.Headers.Location;
            resp.Dispose();
            if (location is null)
            {
                throw new HttpRequestException("redirect without a Location header");
            }

            var next = location.IsAbsoluteUri ? location : new Uri(current, location);
            if (!UpdateUrlPolicy.IsAllowedRedirectTarget(next))
            {
                SecurityEvents.Log("update_verify_failed", "high", ("reason", "redirect_host_not_allowed"));
                throw new HttpRequestException($"REFUSING redirect to {next.Host}: host is not allowed");
            }

            current = next;
        }

        throw new HttpRequestException("too many redirects");
    }

    private static bool IsRedirect(System.Net.HttpStatusCode code) =>
        code is System.Net.HttpStatusCode.MovedPermanently
            or System.Net.HttpStatusCode.Found
            or System.Net.HttpStatusCode.SeeOther
            or System.Net.HttpStatusCode.TemporaryRedirect
            or System.Net.HttpStatusCode.PermanentRedirect;

    private void ShowManifestNotice(NoticeInfo? info)
    {
        try
        {
            var notice = OssNotice.Validate(info?.Id, info?.Text);
            if (notice is null)
            {
                return;
            }

            if (OssNotice.ShowOnce(notice, UpdateState.NoticeAlreadyShown, UpdateState.MarkNoticeShown, _showNoticeToast))
            {
                Log($"updater: notice shown (id={notice.Id})");
            }
        }
        catch (Exception e)
        {
            Log($"updater: notice failed: {e.Message}");
        }
    }

    private static async Task<string> ComputeSha256Async(string path)
    {
        await using var fs = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.Read, 1 << 16, useAsync: true);
        using var sha = SHA256.Create();
        var hash = await sha.ComputeHashAsync(fs).ConfigureAwait(false);
        return Convert.ToHexString(hash).ToLowerInvariant();
    }

    private static void NotifyUpdateReady(string hash, string version)
    {
        if (string.IsNullOrEmpty(hash)) return;
        if (UpdateState.AlreadyNotified(hash)) return;

        var versionLabel = !string.IsNullOrEmpty(version) ? $"v{version}" : "A new version";
        try
        {
            Toasts.ShowNotification(
                "SigmaShake Desktop update ready",
                $"{versionLabel} is downloaded. Open the tray menu and choose \"Restart to apply\".");
            UpdateState.MarkNotified(hash, version);
            Log($"updater: toast fired (hash={ShortHash(hash)} version={(string.IsNullOrEmpty(version) ? "?" : version)})");
        }
        catch (Exception e)
        {
            Log($"updater: showNotification failed: {e}");
        }
    }

    private async Task NotifyDesktopUpdateAsync(string hash, string version)
    {
        var port = _dashboardPort();
        if (port == null) return;

        try
        {
            var token = TokenReader.ReadToken();
            var payload = JsonSerializer.Serialize(new NotifyPayload { Hash = hash, Version = version }, JsonOptions);

            using var req = new HttpRequestMessage(
                HttpMethod.Post,
                $"http://127.0.0.1:{port.Value}/api/notify-desktop-update")
            {
                Content = new StringContent(payload, Encoding.UTF8, "application/json"),
            };
            if (!string.IsNullOrEmpty(token))
            {
                req.Headers.TryAddWithoutValidation("X-SigmaShake-Token", token);
            }

            using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(2));
            using var resp = await _http.SendAsync(req, cts.Token).ConfigureAwait(false);
        }
        catch (Exception e)
        {
            Log($"updater: notifyDesktopUpdate failed: {e}");
        }
    }

    private void SafeNotifyTray()
    {
        try
        {
            _onUpdateReadyChanged();
        }
        catch (Exception e)
        {
            Log($"updater: onUpdateReadyChanged threw: {e}");
        }
    }

    internal static SocketsHttpHandler CreateUpdateHandler() => new()
    {
        AllowAutoRedirect = false,
    };

    private static HttpClient CreateHttpClient()
    {
        var client = new HttpClient(CreateUpdateHandler(), disposeHandler: true)
        {
            Timeout = TimeSpan.FromMinutes(10),
        };
        client.DefaultRequestHeaders.TryAddWithoutValidation(
            "User-Agent", $"SigmaShakeDesktop/{AppInfo.Version} (Windows)");
        return client;
    }

    private static HttpClient CreateHttpClient(HttpMessageHandler handler)
    {
        var client = new HttpClient(handler, disposeHandler: true)
        {
            Timeout = TimeSpan.FromMinutes(10),
        };
        client.DefaultRequestHeaders.TryAddWithoutValidation(
            "User-Agent", $"SigmaShakeDesktop/{AppInfo.Version} (Windows)");
        return client;
    }

    private static void Log(string line) => Logging.Log(line);

    internal static bool IsNewer(string candidate, string current)
    {
        var (cMaj, cMin, cPat) = ParseSemver(candidate);
        var (rMaj, rMin, rPat) = ParseSemver(current);
        if (cMaj != rMaj) return cMaj > rMaj;
        if (cMin != rMin) return cMin > rMin;
        return cPat > rPat;
    }

    internal static (int major, int minor, int patch) ParseSemver(string version)
    {
        if (string.IsNullOrWhiteSpace(version)) return (0, 0, 0);

        var v = version.Trim();
        if (v.Length > 0 && (v[0] == 'v' || v[0] == 'V')) v = v.Substring(1);

        var plus = v.IndexOf('+');
        if (plus >= 0) v = v.Substring(0, plus);
        var dash = v.IndexOf('-');
        if (dash >= 0) v = v.Substring(0, dash);

        var parts = v.Split('.');
        var major = ParsePart(parts, 0);
        var minor = ParsePart(parts, 1);
        var patch = ParsePart(parts, 2);
        return (major, minor, patch);
    }

    private static int ParsePart(string[] parts, int index)
    {
        if (index >= parts.Length) return 0;
        return int.TryParse(parts[index].Trim(), out var n) && n >= 0 ? n : 0;
    }

    private static bool LooksLikeSha256(string? value)
    {
        if (value == null || value.Length != 64) return false;
        foreach (var c in value)
        {
            var hex = (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F');
            if (!hex) return false;
        }
        return true;
    }

    private static string ShortHash(string hash) =>
        hash.Length <= 8 ? hash : hash.Substring(0, 8);

    private static string SanitizeForFile(string value)
    {
        if (string.IsNullOrEmpty(value)) return "";
        var sb = new StringBuilder(value.Length);
        foreach (var c in value)
        {
            var ok = (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') ||
                     (c >= 'A' && c <= 'Z') || c == '.' || c == '-' || c == '_';
            sb.Append(ok ? c : '_');
        }
        return sb.ToString();
    }

    private static void TryDelete(string path)
    {
        try
        {
            if (File.Exists(path)) File.Delete(path);
        }
        catch
        {
        }
    }

    private sealed class LatestInfo
    {
        public string? Version { get; set; }
        public string? Url { get; set; }
        public string? Sha256 { get; set; }
        public string? Notes { get; set; }
        public NoticeInfo? Notice { get; set; }
    }

    private sealed class NoticeInfo
    {
        public string? Id { get; set; }
        public string? Text { get; set; }
        public string? Url { get; set; }
    }

    private sealed class NotifyPayload
    {
        public string Hash { get; set; } = "";
        public string Version { get; set; } = "";
    }
}
