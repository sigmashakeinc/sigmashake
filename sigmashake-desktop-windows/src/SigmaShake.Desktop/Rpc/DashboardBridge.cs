using System.Text.Json;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Ui;
using Ssfw;

namespace SigmaShake.Desktop.Rpc;

internal sealed record DesktopHostInfo(string Platform, bool Glass, bool ReduceTransparency, double Opacity);

internal sealed class DashboardBridge
{
    private const string OpacityMethod = "setWindowOpacity";
    private const string HostInfoMethod = "desktopHostInfo";
    private const string BlobMethod = "saveBlobDownload";
    private const string HostLaneMethod = "getHostLane";

    private readonly Func<double, bool> _applyOpacity;
    private readonly Func<DesktopHostInfo> _hostInfo;
    private readonly BlobDownload _blob;
    private readonly SsfwGateway _gateway;
    private readonly RpcRateLimiter _limiter;

    public DashboardBridge(
        Func<double, bool> applyOpacity,
        SsfwGateway? gateway = null,
        RpcRateLimiter? limiter = null,
        Func<DesktopHostInfo>? hostInfo = null,
        BlobDownload? blob = null,
        SsfwLane? lane = null)
    {
        _applyOpacity = applyOpacity;
        _hostInfo = hostInfo ?? (() => new DesktopHostInfo("windows", false, false, 1.0));
        _blob = blob ?? new BlobDownload();
        _gateway = gateway ?? new SsfwGateway(new SsfwHost(Lookup), lane: lane);
        _limiter = limiter ?? RpcRateLimiter.CreateDefault();
    }

    internal SsfwGateway Gateway => _gateway;

    internal Func<JsonElement, Task<object?>>? Lookup(string name) => name switch
    {
        OpacityMethod => SetOpacity,
        HostInfoMethod => HostInfo,
        BlobMethod => SaveBlob,
        HostLaneMethod => HostLane,
        _ => null,
    };

    private Task<object?> HostLane(JsonElement args)
    {
        var (os, lane) = _gateway.HostLane();
        return Task.FromResult<object?>(new { os, lane });
    }

    private Task<object?> HostInfo(JsonElement args)
    {
        var info = _hostInfo();
        return Task.FromResult<object?>(new
        {
            platform = info.Platform,
            glass = info.Glass,
            reduceTransparency = info.ReduceTransparency,
            opacity = WindowOpacity.Clamp(info.Opacity),
        });
    }

    private Task<object?> SaveBlob(JsonElement args)
    {
        var filename = args.GetProperty("filename").GetString() ?? "";
        var contentB64 = args.GetProperty("contentB64").GetString() ?? "";
        return Task.FromResult<object?>(new { path = _blob.Save(filename, contentB64) });
    }

    private Task<object?> SetOpacity(JsonElement args)
    {
        var value = WindowOpacity.Clamp(args.GetProperty("opacity").GetDouble());
        var applied = _applyOpacity(value);
        return Task.FromResult<object?>(new { ok = applied, opacity = value });
    }

    internal static bool IsAllowedDashboardOrigin(string? source)
    {
        if (!Uri.TryCreate(source, UriKind.Absolute, out var uri))
        {
            return false;
        }

        if (!string.Equals(uri.Scheme, Uri.UriSchemeHttp, StringComparison.OrdinalIgnoreCase))
        {
            return false;
        }

        if (!string.Equals(uri.Host, "127.0.0.1", StringComparison.OrdinalIgnoreCase)
            && !string.Equals(uri.Host, "localhost", StringComparison.OrdinalIgnoreCase))
        {
            return false;
        }

        return LiveDashboardPort.TryGet(out var port) && uri.Port == port;
    }

    internal async Task<string?> HandleAsync(string? source, string? text)
    {
        if (!IsAllowedDashboardOrigin(source))
        {
            Logging.Log($"DashboardBridge: dropped a message from a disallowed origin: {source}");
            return null;
        }

        return text is null ? null : await HandleV1Async(text, source).ConfigureAwait(true);
    }

    private async Task<string?> HandleV1Async(string text, string? source)
    {
        if (RpcLimits.IsOversizedSsfw(text) || !LooksLikeRequest(text))
        {
            return null;
        }

        if (!_limiter.TryAcquire())
        {
            Logging.Log("DashboardBridge: rate limit hit; dropped a message");
            return null;
        }

        return await _gateway.DispatchAsync(text, "main", source).ConfigureAwait(true);
    }

    internal static bool LooksLikeRequest(string text)
    {
        try
        {
            using var doc = JsonDocument.Parse(text);
            return doc.RootElement.ValueKind == JsonValueKind.Object
                && doc.RootElement.TryGetProperty("v", out var v) && v.ValueKind == JsonValueKind.Number
                && doc.RootElement.TryGetProperty("id", out var id) && id.ValueKind == JsonValueKind.String;
        }
        catch (JsonException)
        {
            return false;
        }
    }
}
