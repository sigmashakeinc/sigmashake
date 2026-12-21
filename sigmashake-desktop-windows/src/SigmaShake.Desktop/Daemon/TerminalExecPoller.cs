using System.Net.Http;
using System.Net.Http.Headers;
using System.Text.Json;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Daemon;

internal sealed record TerminalExecEvent(
    string SessionId,
    string Command,
    string Title);

internal sealed record SseFrame(string EventName, string Data);

public sealed class TerminalExecPoller
{
    private const int ReconnectDelayMs = 3_000;

    private readonly Func<int?> _getPort;
    private readonly Func<string> _readToken;
    private readonly Action<TerminalExecEvent> _onEvent;

    internal TerminalExecPoller(
        Func<int?> getPort,
        Func<string> readToken,
        Action<TerminalExecEvent> onEvent)
    {
        _getPort = getPort;
        _readToken = readToken;
        _onEvent = onEvent;
    }

    public CancellationTokenSource Start()
    {
        var cts = new CancellationTokenSource();
        _ = SubscribeLoopAsync(cts.Token);
        return cts;
    }

    private async Task SubscribeLoopAsync(CancellationToken ct)
    {
        try
        {
            while (!ct.IsCancellationRequested)
            {
                try
                {
                    await ConnectAndReadAsync(ct).ConfigureAwait(false);
                }
                catch (OperationCanceledException)
                {
                    return;
                }
                catch (Exception e)
                {
                    Logging.Log(
                        $"terminal-exec: disconnected ({e.GetType().Name}: {e.Message})" +
                        $" — reconnecting in {ReconnectDelayMs / 1000}s");
                }

                try
                {
                    await Task.Delay(ReconnectDelayMs, ct).ConfigureAwait(false);
                }
                catch (OperationCanceledException)
                {
                    return;
                }
            }
        }
        catch (Exception e)
        {
            Logging.Log($"terminal-exec: subscriber loop ended unexpectedly: {e}");
        }
    }

    private async Task ConnectAndReadAsync(CancellationToken ct)
    {
        var port = _getPort();
        if (port is null)
        {
            return;
        }

        var token = _readToken();
        var url = $"http://127.0.0.1:{port}/api/events";

        using var http = new HttpClient { Timeout = Timeout.InfiniteTimeSpan };
        using var req = new HttpRequestMessage(HttpMethod.Get, url);
        req.Headers.Accept.ParseAdd("text/event-stream");
        req.Headers.Add("Cache-Control", "no-cache");
        if (!string.IsNullOrEmpty(token))
        {
            req.Headers.Authorization = new AuthenticationHeaderValue("Bearer", token);
        }

        using var res = await http
            .SendAsync(req, HttpCompletionOption.ResponseHeadersRead, ct)
            .ConfigureAwait(false);

        if ((int)res.StatusCode < 200 || (int)res.StatusCode >= 300)
        {
            Logging.Log(
                $"terminal-exec: unexpected status {(int)res.StatusCode} from /api/events");
            return;
        }

        Logging.Log($"terminal-exec: connected to /api/events (port {port})");

        using var body = await res.Content.ReadAsStreamAsync(ct).ConfigureAwait(false);
        using var reader = new System.IO.StreamReader(body, System.Text.Encoding.UTF8,
            detectEncodingFromByteOrderMarks: false, bufferSize: 4096, leaveOpen: true);

        string? eventName = null;
        var dataBuf = new System.Text.StringBuilder();

        while (!ct.IsCancellationRequested)
        {
            var line = await reader.ReadLineAsync(ct).ConfigureAwait(false);
            if (line is null)
            {
                Logging.Log("terminal-exec: /api/events EOF — will reconnect");
                return;
            }

            if (line.StartsWith("event:", StringComparison.Ordinal))
            {
                eventName = line["event:".Length..].Trim();
                dataBuf.Clear();
            }
            else if (line.StartsWith("data:", StringComparison.Ordinal))
            {
                if (dataBuf.Length > 0) dataBuf.Append('\n');
                dataBuf.Append(line["data:".Length..].Trim());
            }
            else if (line.Length == 0)
            {
                var data = dataBuf.ToString();
                var name = eventName ?? string.Empty;
                eventName = null;
                dataBuf.Clear();

                if (!string.Equals(name, "terminal-exec", StringComparison.Ordinal)
                    || string.IsNullOrEmpty(data))
                {
                    continue;
                }

                var ev = TryParseEvent(data);
                if (ev is null) continue;

                Logging.Log(
                    $"terminal-exec: event (session={ev.SessionId} command={TruncateForLog(ev.Command)})");
                try
                {
                    _onEvent(ev);
                }
                catch (Exception e)
                {
                    Logging.Log($"terminal-exec: handler threw: {e.GetType().Name}: {e.Message}");
                }
            }
        }
    }

    internal static TerminalExecEvent? TryParseEvent(string json)
    {
        try
        {
            using var doc = JsonDocument.Parse(json);
            var root = doc.RootElement;
            if (root.ValueKind != JsonValueKind.Object) return null;

            var sessionId = StringOf(root, "sessionId") ?? string.Empty;
            var command = StringOf(root, "command") ?? string.Empty;
            var title = StringOf(root, "title") ?? string.Empty;

            return new TerminalExecEvent(sessionId, command, title);
        }
        catch
        {
            return null;
        }
    }

    internal static SseFrame? ParseSseFrame(IReadOnlyList<string> lines)
    {
        if (lines is null || lines.Count == 0) return null;

        string? eventName = null;
        var dataBuf = new System.Text.StringBuilder();
        bool seenBlank = false;

        foreach (var line in lines)
        {
            if (line.StartsWith("event:", StringComparison.Ordinal))
            {
                eventName = line["event:".Length..].Trim();
                dataBuf.Clear();
            }
            else if (line.StartsWith("data:", StringComparison.Ordinal))
            {
                if (dataBuf.Length > 0) dataBuf.Append('\n');
                dataBuf.Append(line["data:".Length..].Trim());
            }
            else if (line.Length == 0)
            {
                seenBlank = true;
                break;
            }
        }

        if (!seenBlank) return null;
        if (eventName is null) return null;
        var data = dataBuf.ToString();
        if (data.Length == 0) return null;

        return new SseFrame(eventName, data);
    }

    private static string? StringOf(JsonElement el, string key) =>
        el.TryGetProperty(key, out var v) && v.ValueKind == JsonValueKind.String
            ? v.GetString()
            : null;

    private static string TruncateForLog(string s) =>
        s.Length > 60 ? s[..60] + "..." : s;
}
