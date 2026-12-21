using System.IO.Pipes;
using System.Text;
using System.Text.Json;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Integration;

internal static class ArgvPipe
{
    internal const int MaxLineBytes = 64 * 1024;

    internal const int MaxArgs = 64;

    internal static readonly TimeSpan ReadTimeout = TimeSpan.FromSeconds(5);

    internal static NamedPipeServerStream CreateServer(string pipeName) =>
        new(
            pipeName,
            PipeDirection.In,
            NamedPipeServerStream.MaxAllowedServerInstances,
            PipeTransmissionMode.Byte,
            PipeOptions.Asynchronous | PipeOptions.CurrentUserOnly);

    internal static NamedPipeClientStream CreateClient(string pipeName) =>
        new(".", pipeName, PipeDirection.Out, PipeOptions.CurrentUserOnly);

    internal static async Task<string?> ReadBoundedAsync(Stream stream, CancellationToken ct)
    {
        var buffer = new byte[MaxLineBytes + 1];
        var total = 0;
        while (total < buffer.Length)
        {
            var n = await stream.ReadAsync(buffer.AsMemory(total, buffer.Length - total), ct).ConfigureAwait(false);
            if (n == 0)
            {
                break;
            }

            total += n;
        }

        if (total > MaxLineBytes)
        {
            return null;
        }

        return Encoding.UTF8.GetString(buffer, 0, total).Trim();
    }

    internal static string[]? ParseForwarded(string? line)
    {
        if (string.IsNullOrWhiteSpace(line))
        {
            return null;
        }

        try
        {
            var args = JsonSerializer.Deserialize<string[]>(line);
            if (args is null || args.Length == 0 || args.Length > MaxArgs)
            {
                return null;
            }

            foreach (var a in args)
            {
                if (a is null)
                {
                    return null;
                }
            }

            return args;
        }
        catch (JsonException)
        {
            return null;
        }
    }

    private static void DisconnectQuietly(NamedPipeServerStream server)
    {
        try
        {
            if (server.IsConnected)
            {
                server.Disconnect();
            }
        }
        catch (Exception e) when (e is IOException or InvalidOperationException or ObjectDisposedException)
        {
        }
    }

    internal static async Task<string[]?> ReceiveOneAsync(
        NamedPipeServerStream server,
        CancellationToken ct,
        TimeSpan? readTimeout = null)
    {
        await server.WaitForConnectionAsync(ct).ConfigureAwait(false);

        string? line;
        using var readCts = CancellationTokenSource.CreateLinkedTokenSource(ct);
        readCts.CancelAfter(readTimeout ?? ReadTimeout);
        try
        {
            line = await ReadBoundedAsync(server, readCts.Token).ConfigureAwait(false);
        }
        catch (OperationCanceledException) when (!ct.IsCancellationRequested)
        {
            Logging.Log("[single-instance] forwarded argv dropped: peer stalled past the read deadline");
            return null;
        }
        finally
        {
            DisconnectQuietly(server);
        }

        if (line is null)
        {
            Logging.Log($"[single-instance] forwarded argv dropped: more than {MaxLineBytes} bytes");
            return null;
        }

        if (line.Length == 0)
        {
            return null;
        }

        var parsed = ParseForwarded(line);
        if (parsed is null)
        {
            Logging.Log("[single-instance] forwarded argv dropped: not a JSON array of 1.." + MaxArgs + " strings");
        }

        return parsed;
    }
}
