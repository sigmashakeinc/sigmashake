using System.Net.Http;
using System.Net.Http.Headers;
using System.Text.Json;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Daemon;

internal sealed record PendingRow(
    string Id,
    string? Tool,
    string? Target,
    string? Prompt,
    string? RuleMessage);

internal sealed record PendingFetchResult(
    bool Ok,
    bool IsUnauthorized,
    IReadOnlyList<PendingRow> Rows);

internal sealed class PendingDedupeTracker
{
    private readonly HashSet<string> _notified = new(StringComparer.Ordinal);

    private int _lastCountOnlyNotified = -1;

    public IReadOnlyList<(string Title, string Body, string ClickAction)> Tick(
        int pendingCount,
        PendingFetchResult? fetch)
    {
        if (pendingCount <= 0)
        {
            _notified.Clear();
            _lastCountOnlyNotified = -1;
            return Array.Empty<(string, string, string)>();
        }

        if (fetch is null || !fetch.Ok || fetch.IsUnauthorized)
        {
            return EmitCountOnly(pendingCount);
        }

        if (fetch.Rows.Count == 0)
        {
            return EmitCountOnly(pendingCount);
        }

        _lastCountOnlyNotified = -1;

        var liveIds = new HashSet<string>(StringComparer.Ordinal);
        foreach (var row in fetch.Rows)
        {
            if (!string.IsNullOrEmpty(row.Id))
                liveIds.Add(row.Id);
        }
        _notified.IntersectWith(liveIds);

        var results = new List<(string, string, string)>();
        foreach (var row in fetch.Rows)
        {
            if (string.IsNullOrEmpty(row.Id)) continue;
            if (!_notified.Add(row.Id)) continue;

            var target = !string.IsNullOrEmpty(row.Target) ? row.Target
                : !string.IsNullOrEmpty(row.Tool) ? row.Tool
                : "agent";
            var body = !string.IsNullOrEmpty(row.Tool)
                ? $"{row.Tool} - {target}"
                : target;
            results.Add(("Session needs your approval", body, "open"));
        }
        return results;
    }

    private IReadOnlyList<(string, string, string)> EmitCountOnly(int pendingCount)
    {
        if (pendingCount == _lastCountOnlyNotified)
        {
            return Array.Empty<(string, string, string)>();
        }
        _lastCountOnlyNotified = pendingCount;
        var noun = pendingCount == 1 ? "session" : "sessions";
        return new[]
        {
            ("SigmaShake",
             $"{pendingCount} agent {noun} waiting for approval",
             "open"),
        };
    }
}

public sealed class PendingAskPoller
{
    private const int PollIntervalMs = 4_000;

    private static readonly HttpClient Http = new(new SocketsHttpHandler
    {
        AllowAutoRedirect = false,
        PooledConnectionLifetime = TimeSpan.FromSeconds(2),
    })
    {
        Timeout = Timeout.InfiniteTimeSpan,
    };

    private readonly PendingDedupeTracker _dedup = new();

    private readonly Func<int?> _getPort;
    private readonly Action<string, string, string?> _showBalloon;
    private readonly Action<int> _setPendingCount;
    private readonly Func<string> _readToken;

    public PendingAskPoller(
        Func<int?> getPort,
        Action<string, string, string?> showBalloon,
        Action<int> setPendingCount,
        Func<string>? readToken = null)
    {
        _getPort = getPort;
        _showBalloon = showBalloon;
        _setPendingCount = setPendingCount;
        _readToken = readToken ?? TokenReader.ReadToken;
    }

    public CancellationTokenSource Start()
    {
        var cts = new CancellationTokenSource();
        _ = PollLoopAsync(cts.Token);
        return cts;
    }

    private async Task PollLoopAsync(CancellationToken ct)
    {
        try
        {
            await PollOnceAsync(ct).ConfigureAwait(false);
            while (!ct.IsCancellationRequested)
            {
                await Task.Delay(PollIntervalMs, ct).ConfigureAwait(false);
                await PollOnceAsync(ct).ConfigureAwait(false);
            }
        }
        catch (OperationCanceledException)
        {
        }
        catch (Exception e)
        {
            Logging.Log($"pending-ask: poll loop ended unexpectedly: {e}");
        }
    }

    internal async Task PollOnceAsync(CancellationToken ct = default)
    {
        var port = _getPort();
        if (port is null)
        {
            TrySetCount(0);
            return;
        }

        int pending;
        try
        {
            pending = await FetchPendingCountAsync(port.Value, ct).ConfigureAwait(false);
        }
        catch (OperationCanceledException) { throw; }
        catch (Exception e)
        {
            Logging.Log($"pending-ask: /api/health probe failed: {e.GetType().Name}: {e.Message}");
            TrySetCount(0);
            return;
        }

        TrySetCount(pending);

        PendingFetchResult? fetchResult = null;
        if (pending > 0)
        {
            try
            {
                fetchResult = await FetchPendingRowsAsync(port.Value, ct).ConfigureAwait(false);
            }
            catch (OperationCanceledException) { throw; }
            catch (Exception e)
            {
                Logging.Log($"pending-ask: /api/json/pending fetch failed: {e.GetType().Name}: {e.Message}");
            }
        }

        var notifications = _dedup.Tick(pending, fetchResult);
        foreach (var (title, body, clickAction) in notifications)
        {
            TryBalloon(title, body, clickAction);
            Logging.Log($"pending-ask: balloon fired — {body}");
        }
    }

    internal async Task<int> FetchPendingCountAsync(int port, CancellationToken ct = default)
    {
        using var linked = CancellationTokenSource.CreateLinkedTokenSource(ct);
        linked.CancelAfter(3000);
        try
        {
            using var req = new HttpRequestMessage(HttpMethod.Get, $"http://127.0.0.1:{port}/api/health");
            using var res = await Http.SendAsync(req, HttpCompletionOption.ResponseContentRead, linked.Token)
                .ConfigureAwait(false);
            if (!res.IsSuccessStatusCode) return 0;
            var body = await res.Content.ReadAsStringAsync(linked.Token).ConfigureAwait(false);
            using var doc = JsonDocument.Parse(body);
            var root = doc.RootElement;
            if (root.ValueKind == JsonValueKind.Object
                && root.TryGetProperty("pending", out var pEl)
                && pEl.ValueKind == JsonValueKind.Number
                && pEl.TryGetInt32(out var n))
            {
                return n < 0 ? 0 : n;
            }
            return 0;
        }
        catch (OperationCanceledException) { throw; }
        catch
        {
            return 0;
        }
    }

    internal async Task<PendingFetchResult> FetchPendingRowsAsync(int port, CancellationToken ct = default)
    {
        using var linked = CancellationTokenSource.CreateLinkedTokenSource(ct);
        linked.CancelAfter(3000);
        try
        {
            var token = _readToken();
            using var req = new HttpRequestMessage(HttpMethod.Get, $"http://127.0.0.1:{port}/api/json/pending");
            if (!string.IsNullOrEmpty(token))
            {
                req.Headers.Authorization = new AuthenticationHeaderValue("Bearer", token);
            }
            using var res = await Http.SendAsync(req, HttpCompletionOption.ResponseContentRead, linked.Token)
                .ConfigureAwait(false);

            if ((int)res.StatusCode == 401)
            {
                return new PendingFetchResult(Ok: false, IsUnauthorized: true, Rows: Array.Empty<PendingRow>());
            }
            if (!res.IsSuccessStatusCode)
            {
                return new PendingFetchResult(Ok: false, IsUnauthorized: false, Rows: Array.Empty<PendingRow>());
            }

            var body = await res.Content.ReadAsStringAsync(linked.Token).ConfigureAwait(false);
            var rows = ParsePendingRows(body);
            return new PendingFetchResult(Ok: true, IsUnauthorized: false, Rows: rows);
        }
        catch (OperationCanceledException) { throw; }
        catch (Exception e)
        {
            Logging.Log($"pending-ask: FetchPendingRowsAsync error: {e.GetType().Name}: {e.Message}");
            return new PendingFetchResult(Ok: false, IsUnauthorized: false, Rows: Array.Empty<PendingRow>());
        }
    }

    internal static IReadOnlyList<PendingRow> ParsePendingRows(string json)
    {
        try
        {
            using var doc = JsonDocument.Parse(json);
            var root = doc.RootElement;
            if (root.ValueKind != JsonValueKind.Array) return Array.Empty<PendingRow>();

            var list = new List<PendingRow>(root.GetArrayLength());
            foreach (var el in root.EnumerateArray())
            {
                if (el.ValueKind != JsonValueKind.Object) continue;

                string? id = StringOf(el, "id");
                if (string.IsNullOrEmpty(id)) continue;

                string? ruleMessage = StringOf(el, "ruleMessage");
                string? prompt = StringOf(el, "prompt");

                string? tool = null;
                string? target = null;

                if (el.TryGetProperty("toolCall", out var toolCallEl)
                    && toolCallEl.ValueKind == JsonValueKind.Object)
                {
                    tool = StringOf(toolCallEl, "tool");

                    if (toolCallEl.TryGetProperty("input", out var inputEl)
                        && inputEl.ValueKind == JsonValueKind.Object)
                    {
                        target = DeriveTarget(inputEl, ruleMessage, tool);
                    }
                }

                if (string.IsNullOrEmpty(target))
                {
                    target = !string.IsNullOrEmpty(ruleMessage) ? ruleMessage
                           : !string.IsNullOrEmpty(tool) ? tool
                           : null;
                }

                list.Add(new PendingRow(
                    Id: id,
                    Tool: tool,
                    Target: target,
                    Prompt: prompt,
                    RuleMessage: ruleMessage));
            }
            return list;
        }
        catch
        {
            return Array.Empty<PendingRow>();
        }
    }

    private static string? DeriveTarget(JsonElement inputEl, string? ruleMessage, string? tool)
    {
        var filePath = StringOf(inputEl, "file_path");
        if (!string.IsNullOrEmpty(filePath))
        {
            return Basename(filePath);
        }

        var command = StringOf(inputEl, "command");
        if (!string.IsNullOrEmpty(command))
        {
            return command.Length > 60 ? command[..60] : command;
        }

        var cwd = StringOf(inputEl, "cwd");
        if (!string.IsNullOrEmpty(cwd))
        {
            return Basename(cwd);
        }

        if (!string.IsNullOrEmpty(ruleMessage))
        {
            return ruleMessage;
        }

        return tool;
    }

    private static string Basename(string path)
    {
        if (string.IsNullOrEmpty(path)) return path;
        var parts = path.Replace('\\', '/').Split('/');
        for (var i = parts.Length - 1; i >= 0; i--)
        {
            if (!string.IsNullOrEmpty(parts[i])) return parts[i];
        }
        return path;
    }

    private static string? StringOf(JsonElement el, string key) =>
        el.TryGetProperty(key, out var v) && v.ValueKind == JsonValueKind.String
            ? v.GetString()
            : null;

    private void TryBalloon(string title, string body, string? clickAction)
    {
        try
        {
            _showBalloon(title, body, clickAction);
        }
        catch (Exception e)
        {
            Logging.Log($"pending-ask: ShowBalloon failed: {e.GetType().Name}: {e.Message}");
        }
    }

    private void TrySetCount(int count)
    {
        try
        {
            _setPendingCount(count);
        }
        catch (Exception e)
        {
            Logging.Log($"pending-ask: SetPendingCount failed: {e.GetType().Name}: {e.Message}");
        }
    }
}
