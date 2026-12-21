using System.Text;
using SigmaShake.Desktop.Core;
using Ssfw;

namespace SigmaShake.Desktop.Rpc;

internal sealed class SsfwEvents
{
    internal const int MessageLimit = 4000;

    private const string Ellipsis = "...";

    private readonly SsfwEventEmitter _emitter;
    private readonly Func<int> _livePort;

    public SsfwEvents(SsfwLane? lane = null, Func<int>? livePort = null)
    {
        _livePort = livePort ?? SsfwGateway.LivePortOrZero;
        _emitter = new SsfwEventEmitter(SsfwOs.Win, lane ?? SsfwGateway.CurrentLane());
    }

    public string? Emit(SsfwEvent evt, ISsfwValue payload, string window, string origin)
    {
        try
        {
            var delivery = _emitter.Fan(evt, payload, new[] { new SsfwEventTarget(window, origin, _livePort()) })[0];
            if (delivery.Envelope is null)
            {
                Logging.Log($"ssfw event '{SsfwWire.Name(evt)}' not sent to '{window}': {delivery.Decision.Reason}");
            }
            return delivery.Envelope;
        }
        catch (InvalidOperationException e)
        {
            Logging.Log($"ssfw event '{SsfwWire.Name(evt)}' dropped: {e.Message}");
            return null;
        }
    }

    public string? SetupStatus(SetupStatus status, string window, string origin) =>
        Emit(SsfwEvent.SetupStatus, ToPayload(status), window, origin);

    internal static SetupStatusPayload ToPayload(SetupStatus status)
    {
        var message = status.Message;
        SetupStatusPayloadStatus state;
        try
        {
            state = SsfwWire.ParseSetupStatusPayloadStatus(status.Status);
        }
        catch (ArgumentOutOfRangeException)
        {
            state =SetupStatusPayloadStatus.Error;
            message = $"Unknown startup status '{status.Status}'." + (message is null ? "" : " " + message);
        }

        SetupStatusPayloadStage? stage = null;
        if (status.Stage is not null)
        {
            try
            {
                stage = SsfwWire.ParseSetupStatusPayloadStage(status.Stage);
            }
            catch (ArgumentOutOfRangeException)
            {
            }
        }

        return new SetupStatusPayload(
            state,
            Bytes: status.Bytes is { } b ? Math.Max(0, b) : null,
            Message: message is null ? null : Clip(message, MessageLimit),
            Percent: status.Percent is { } p ? Math.Clamp(p, 0, 100) : null,
            Stage: stage,
            Total: status.Total is { } t ? Math.Max(0, t) : null);
    }

    internal static string Clip(string text, int limit)
    {
        if (CodePoints(text) <= limit)
        {
            return text;
        }

        var keep = limit - Ellipsis.Length;
        var builder = new StringBuilder(text.Length);
        var count = 0;
        foreach (var rune in text.EnumerateRunes())
        {
            if (count == keep)
            {
                break;
            }
            builder.Append(rune.ToString());
            count++;
        }
        return builder.Append(Ellipsis).ToString();
    }

    internal static int CodePoints(string text)
    {
        var count = 0;
        foreach (var _ in text.EnumerateRunes())
        {
            count++;
        }
        return count;
    }
}
