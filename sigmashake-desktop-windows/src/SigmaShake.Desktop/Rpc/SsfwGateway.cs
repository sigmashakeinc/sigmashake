using System.Text;
using System.Text.Json;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using Ssfw;

namespace SigmaShake.Desktop.Rpc;

internal sealed class SsfwGateway
{
    private readonly SsfwDispatcher _dispatcher;
    private readonly Func<int> _livePort;
    private long _sequence;

    public SsfwGateway(
        ISsfwHost host,
        SsfwLane? lane = null,
        string? version = null,
        Func<int>? livePort = null)
    {
        Lane = lane ?? CurrentLane();
        _livePort = livePort ?? LivePortOrZero;
        _dispatcher = new SsfwDispatcher(host, version ?? AppInfo.Version);
    }

    public SsfwLane Lane { get; }

    internal static SsfwLane CurrentLane() => AppPackage.IsPackaged ? SsfwLane.Msix : SsfwLane.Direct;

    internal static int LivePortOrZero() => LiveDashboardPort.TryGet(out var port) ? port : 0;

    internal static string OriginOf(string? source)
    {
        if (!Uri.TryCreate(source, UriKind.Absolute, out var uri))
        {
            return "";
        }
        return uri.IsDefaultPort
            ? $"{uri.Scheme}://{uri.Host}"
            : $"{uri.Scheme}://{uri.Host}:{uri.Port}";
    }

    internal (string Os, string Lane) HostLane() => (SsfwWire.Name(HostOs), SsfwWire.Name(Lane));

    private static SsfwOs HostOs => SsfwOs.Win;

    private SsfwContext ContextFor(string window, string? source) =>
        new(window, HostOs, Lane, OriginOf(source), _livePort());

    public Task<string> DispatchAsync(string raw, string window, string? source, CancellationToken ct = default) =>
        _dispatcher.DispatchAsync(raw, ContextFor(window, source), ct);

    public Task<string> DispatchMethodAsync(string method, string window, string? source, CancellationToken ct = default)
    {
        var id = "host-" + Interlocked.Increment(ref _sequence).ToString(System.Globalization.CultureInfo.InvariantCulture);
        using var stream = new MemoryStream();
        using (var writer = new Utf8JsonWriter(stream))
        {
            writer.WriteStartObject();
            writer.WriteNumber("v", SsfwContract.ProtocolVersion);
            writer.WriteString("id", id);
            writer.WriteString("method", method);
            writer.WriteStartObject("params");
            writer.WriteEndObject();
            writer.WriteEndObject();
        }
        return DispatchAsync(Encoding.UTF8.GetString(stream.ToArray()), window, source, ct);
    }

    internal static bool IsOk(string reply)
    {
        try
        {
            using var doc = JsonDocument.Parse(reply);
            return doc.RootElement.TryGetProperty("ok", out var ok) && ok.ValueKind == JsonValueKind.True;
        }
        catch (JsonException)
        {
            return false;
        }
    }

    public Task<string> SelfCheckLineAsync() =>
        _dispatcher.SelfCheckLineAsync(new SsfwContext("main", HostOs, Lane, "", _livePort()));

}
