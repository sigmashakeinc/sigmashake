using System.Globalization;
using System.Net.Http;
using System.Net.Http.Headers;
using System.Text.Json;
using System.Text.Json.Serialization;

namespace SigmaShake.Desktop.Core;

public enum TelemetryEvent
{
    AppStart,
    AppStop,
    DaemonAdopted,
    DaemonSpawned,
    DaemonUnhealthy,
    UpdateCheck,
    Other,
}

public readonly record struct TelemetryStats(long Exported, long Dropped, long Rejected);

public sealed class Telemetry : IDisposable
{
    private const int MaxBufferedRecords = 256;
    private const int DefaultFlushThreshold = 64;
    private static readonly TimeSpan DefaultFlushInterval = TimeSpan.FromSeconds(5);
    private static readonly TimeSpan RequestTimeout = TimeSpan.FromSeconds(2);
    private static readonly TimeSpan DefaultShutdownTimeout = TimeSpan.FromMilliseconds(2250);
    private const int MaxResponseBytes = 4 * 1024;
    private const int MaxRequestBytes = 4 * 1024 * 1024;
    private const int MaxVersionLength = 64;
    private const int MaxExceptionTypeLength = 128;
    private const string ServiceName = "sigmashake-desktop-windows";

    private const string Platform = "win32";

    private static readonly JsonSerializerOptions JsonOptions = new()
    {
        DefaultIgnoreCondition = JsonIgnoreCondition.WhenWritingNull,
    };

    public static Telemetry Shared { get; } = new();

    private readonly Uri? _endpoint;
    private readonly Uri? _postUri;
    private readonly HttpClient _http;
    private readonly TimeSpan _flushInterval;
    private readonly int _flushThreshold;
    private readonly int _maxRequestBytes;
    private readonly int _maxResponseBytes;
    private readonly Func<string> _nowUnixNano;
    private readonly long _startTicks = Environment.TickCount64;

    private readonly object _gate = new();
    private readonly List<Record> _buffer = new();
    private bool _sealed;

    private readonly SemaphoreSlim _wake = new(0, 1);
    private readonly ManualResetEventSlim _loopDone = new(false);

    private long _exported;
    private long _dropped;
    private long _rejected;

    public Telemetry() : this(endpointOverride: null)
    {
    }

    internal Telemetry(
        string? endpointOverride,
        HttpMessageHandler? handler = null,
        TimeSpan? flushInterval = null,
        int flushThreshold = DefaultFlushThreshold,
        int? maxRequestBytesOverride = null,
        int? maxResponseBytesOverride = null,
        Func<string>? nowUnixNano = null)
    {
        _endpoint = ResolveEndpoint(endpointOverride);
        _flushInterval = flushInterval is { } iv && iv > TimeSpan.Zero ? iv : DefaultFlushInterval;
        _flushThreshold = Math.Max(1, flushThreshold);
        _maxRequestBytes = maxRequestBytesOverride ?? MaxRequestBytes;
        _maxResponseBytes = maxResponseBytesOverride ?? MaxResponseBytes;
        _nowUnixNano = nowUnixNano ?? CurrentUnixNano;
        _http = handler is not null
            ? new HttpClient(handler, disposeHandler: false) { Timeout = RequestTimeout }
            : new HttpClient { Timeout = RequestTimeout };

        if (_endpoint is null)
        {
            _loopDone.Set();
            return;
        }

        _postUri = new Uri(_endpoint.ToString().TrimEnd('/') + "/v1/logs");
        _ = Task.Run(RunLoopAsync);
    }

    public void Emit(TelemetryEvent evt, string appVersion, long uptimeS, bool daemonHealthy)
    {
        if (_endpoint is null) return;
        try
        {
            EnqueueAndMaybeWake(new Record(
                NormalizeEvent(evt),
                SanitizeIdentifier(appVersion, MaxVersionLength),
                Math.Max(0, uptimeS),
                daemonHealthy,
                _nowUnixNano(),
                IsCrash: false,
                ExceptionType: "",
                Terminating: false));
        }
        catch
        {
        }
    }

    public void Emit(TelemetryEvent evt, bool daemonHealthy) =>
        Emit(evt, AppInfo.Version, ElapsedUptimeSeconds(), daemonHealthy);

    public void EmitCrash(string? exceptionTypeName, bool terminating)
    {
        if (_endpoint is null) return;
        try
        {
            EnqueueAndMaybeWake(new Record(
                TelemetryEvent.Other,
                SanitizeIdentifier(AppInfo.Version, MaxVersionLength),
                ElapsedUptimeSeconds(),
                false,
                _nowUnixNano(),
                IsCrash: true,
                ExceptionType: SanitizeIdentifier(exceptionTypeName, MaxExceptionTypeLength),
                Terminating: terminating));
        }
        catch
        {
        }
    }

    public TelemetryStats Stats() => new(
        Interlocked.Read(ref _exported),
        Interlocked.Read(ref _dropped),
        Interlocked.Read(ref _rejected));

    public void Shutdown(TimeSpan? timeout = null)
    {
        if (_endpoint is null) return;
        lock (_gate)
        {
            _sealed = true;
        }
        TryWake();
        _loopDone.Wait(timeout ?? DefaultShutdownTimeout);
    }

    public void Dispose()
    {
        Shutdown(TimeSpan.Zero);
        _http.Dispose();
    }

    private readonly record struct Record(
        TelemetryEvent Event,
        string AppVersion,
        long UptimeS,
        bool DaemonHealthy,
        string TimeUnixNano,
        bool IsCrash,
        string ExceptionType,
        bool Terminating);

    private void EnqueueAndMaybeWake(Record record)
    {
        bool shouldWake;
        lock (_gate)
        {
            if (_sealed || _buffer.Count >= MaxBufferedRecords)
            {
                Interlocked.Increment(ref _dropped);
                return;
            }
            _buffer.Add(record);
            shouldWake = _buffer.Count >= _flushThreshold;
        }
        if (shouldWake) TryWake();
    }

    private void TryWake()
    {
        try
        {
            _wake.Release();
        }
        catch (SemaphoreFullException)
        {
        }
    }

    private async Task RunLoopAsync()
    {
        using var timer = new PeriodicTimer(_flushInterval);
        Task<bool>? tick = null;
        Task? wake = null;
        while (true)
        {
            bool stop;
            lock (_gate) { stop = _sealed; }
            if (stop) break;

            tick ??= timer.WaitForNextTickAsync().AsTask();
            wake ??= _wake.WaitAsync();
            var signalled = await Task.WhenAny(tick, wake).ConfigureAwait(false);
            if (ReferenceEquals(signalled, tick)) tick = null; else wake = null;
            await FlushOnceAsync().ConfigureAwait(false);
        }
        await FlushOnceAsync().ConfigureAwait(false);
        _loopDone.Set();
    }

    private async Task FlushOnceAsync()
    {
        List<Record> batch;
        lock (_gate)
        {
            if (_buffer.Count == 0) return;
            batch = new List<Record>(_buffer);
            _buffer.Clear();
        }

        try
        {
            var body = BuildPayload(batch);
            if (body.Length > _maxRequestBytes)
            {
                Interlocked.Add(ref _dropped, batch.Count);
                return;
            }

            using var cts = new CancellationTokenSource(RequestTimeout);
            using var content = new ByteArrayContent(body);
            content.Headers.ContentType = new MediaTypeHeaderValue("application/json");
            using var response = await _http.PostAsync(_postUri, content, cts.Token).ConfigureAwait(false);
            var responseBytes = await ReadBoundedAsync(response.Content, _maxResponseBytes, cts.Token)
                .ConfigureAwait(false);

            if (!response.IsSuccessStatusCode)
            {
                Interlocked.Add(ref _dropped, batch.Count);
                return;
            }

            var rejected = Math.Min(batch.Count, ParseRejectedCount(responseBytes));
            Interlocked.Add(ref _rejected, rejected);
            Interlocked.Add(ref _exported, batch.Count - rejected);
        }
        catch
        {
            Interlocked.Add(ref _dropped, batch.Count);
        }
    }

    private static async Task<byte[]> ReadBoundedAsync(HttpContent content, int maxBytes, CancellationToken ct)
    {
        await using var stream = await content.ReadAsStreamAsync(ct).ConfigureAwait(false);
        var buffer = new byte[maxBytes];
        var total = 0;
        while (total < buffer.Length)
        {
            var read = await stream.ReadAsync(buffer.AsMemory(total, buffer.Length - total), ct).ConfigureAwait(false);
            if (read <= 0) break;
            total += read;
        }
        return total == buffer.Length ? buffer : buffer[..total];
    }

    private long ElapsedUptimeSeconds() => Math.Max(0, (Environment.TickCount64 - _startTicks) / 1000);

    private static string CurrentUnixNano() =>
        (DateTimeOffset.UtcNow.ToUnixTimeMilliseconds() * 1_000_000L).ToString(CultureInfo.InvariantCulture);

    private static TelemetryEvent NormalizeEvent(TelemetryEvent evt) =>
        Enum.IsDefined(evt) ? evt : TelemetryEvent.Other;

    private static string EventName(TelemetryEvent evt) => evt switch
    {
        TelemetryEvent.AppStart => "appStart",
        TelemetryEvent.AppStop => "appStop",
        TelemetryEvent.DaemonAdopted => "daemonAdopted",
        TelemetryEvent.DaemonSpawned => "daemonSpawned",
        TelemetryEvent.DaemonUnhealthy => "daemonUnhealthy",
        TelemetryEvent.UpdateCheck => "updateCheck",
        _ => "other",
    };

    private static string SanitizeIdentifier(string? value, int maxLength)
    {
        if (string.IsNullOrEmpty(value) || value.Length > maxLength) return "unknown";
        if (!IsAsciiAlphanumeric(value[0])) return "unknown";
        foreach (var c in value)
        {
            if (!IsAsciiAlphanumeric(c) && c != '.' && c != '+' && c != '-' && c != '_') return "unknown";
        }
        return value;
    }

    private static bool IsAsciiAlphanumeric(char c) =>
        (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9');

    internal static Uri? ResolveEndpoint(string? overrideValue)
    {
        var raw = (overrideValue ?? Environment.GetEnvironmentVariable("SSG_OTEL_ENDPOINT"))?.Trim();
        if (string.IsNullOrEmpty(raw)) return null;
        if (!Uri.TryCreate(raw, UriKind.Absolute, out var uri)) return null;
        if (uri.Scheme != Uri.UriSchemeHttp && uri.Scheme != Uri.UriSchemeHttps) return null;
        if (string.IsNullOrEmpty(uri.Host)) return null;
        return uri;
    }

    private static long ParseRejectedCount(byte[] body)
    {
        if (body.Length == 0) return 0;
        try
        {
            using var doc = JsonDocument.Parse(body);
            if (!doc.RootElement.TryGetProperty("partialSuccess", out var partial)) return 0;
            if (!partial.TryGetProperty("rejectedLogRecords", out var rejected)) return 0;
            return rejected.ValueKind switch
            {
                JsonValueKind.String => long.TryParse(rejected.GetString(), out var parsed) ? Math.Max(0, parsed) : 0,
                JsonValueKind.Number => rejected.TryGetInt64(out var value) ? Math.Max(0, value) : 0,
                _ => 0,
            };
        }
        catch (JsonException)
        {
            return 0;
        }
    }

    private byte[] BuildPayload(IReadOnlyList<Record> batch)
    {
        var groups = new List<OtlpResourceLogs>();
        var indexByVersion = new Dictionary<string, int>(StringComparer.Ordinal);

        foreach (var record in batch)
        {
            if (!indexByVersion.TryGetValue(record.AppVersion, out var index))
            {
                index = groups.Count;
                indexByVersion[record.AppVersion] = index;
                groups.Add(new OtlpResourceLogs
                {
                    Resource = new OtlpResource
                    {
                        Attributes = new List<OtlpAttribute>
                        {
                            StringAttr("service.name", ServiceName),
                            StringAttr("service.version", record.AppVersion),
                        },
                    },
                    ScopeLogs = new List<OtlpScopeLogs>
                    {
                        new() { Scope = new OtlpScope { Name = ServiceName } },
                    },
                });
            }

            var attributes = new List<OtlpAttribute>
            {
                StringAttr("appVersion", record.AppVersion),
                StringAttr("os", Platform),
                IntAttr("uptimeS", record.UptimeS),
                BoolAttr("daemonHealthy", record.DaemonHealthy),
            };
            if (record.IsCrash)
            {
                attributes.Add(StringAttr("exceptionType", record.ExceptionType));
                attributes.Add(BoolAttr("terminating", record.Terminating));
            }

            groups[index].ScopeLogs[0].LogRecords.Add(new OtlpLogRecord
            {
                TimeUnixNano = record.TimeUnixNano,
                SeverityNumber = record.IsCrash ? 17 : 9,
                Body = new OtlpAnyValue { StringValue = EventName(record.Event) },
                Attributes = attributes,
            });
        }

        return JsonSerializer.SerializeToUtf8Bytes(new OtlpPayload { ResourceLogs = groups }, JsonOptions);
    }

    private static OtlpAttribute StringAttr(string key, string value) =>
        new() { Key = key, Value = new OtlpAnyValue { StringValue = value } };

    private static OtlpAttribute IntAttr(string key, long value) =>
        new() { Key = key, Value = new OtlpAnyValue { IntValue = value.ToString(CultureInfo.InvariantCulture) } };

    private static OtlpAttribute BoolAttr(string key, bool value) =>
        new() { Key = key, Value = new OtlpAnyValue { BoolValue = value } };

    private sealed class OtlpPayload
    {
        [JsonPropertyName("resourceLogs")]
        public List<OtlpResourceLogs> ResourceLogs { get; set; } = new();
    }

    private sealed class OtlpResourceLogs
    {
        [JsonPropertyName("resource")]
        public OtlpResource Resource { get; set; } = new();

        [JsonPropertyName("scopeLogs")]
        public List<OtlpScopeLogs> ScopeLogs { get; set; } = new();
    }

    private sealed class OtlpResource
    {
        [JsonPropertyName("attributes")]
        public List<OtlpAttribute> Attributes { get; set; } = new();
    }

    private sealed class OtlpScopeLogs
    {
        [JsonPropertyName("scope")]
        public OtlpScope Scope { get; set; } = new();

        [JsonPropertyName("logRecords")]
        public List<OtlpLogRecord> LogRecords { get; set; } = new();
    }

    private sealed class OtlpScope
    {
        [JsonPropertyName("name")]
        public string Name { get; set; } = "";
    }

    private sealed class OtlpLogRecord
    {
        [JsonPropertyName("timeUnixNano")]
        public string TimeUnixNano { get; set; } = "";

        [JsonPropertyName("severityNumber")]
        public int SeverityNumber { get; set; }

        [JsonPropertyName("body")]
        public OtlpAnyValue Body { get; set; } = new();

        [JsonPropertyName("attributes")]
        public List<OtlpAttribute> Attributes { get; set; } = new();
    }

    private sealed class OtlpAttribute
    {
        [JsonPropertyName("key")]
        public string Key { get; set; } = "";

        [JsonPropertyName("value")]
        public OtlpAnyValue Value { get; set; } = new();
    }

    private sealed class OtlpAnyValue
    {
        [JsonPropertyName("stringValue")]
        public string? StringValue { get; set; }

        [JsonPropertyName("intValue")]
        public string? IntValue { get; set; }

        [JsonPropertyName("boolValue")]
        public bool? BoolValue { get; set; }
    }
}
