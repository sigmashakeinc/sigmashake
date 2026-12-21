using Microsoft.Web.WebView2.Core;
using Ssfw;

namespace SigmaShake.Desktop.Core;

internal sealed record EngineCheck(SsfwEngineRecord Record, string Warning, bool RuntimeMissing)
{
    internal object Health => new
    {
        engineFloor = Record.Floor,
        engineVersion = Record.Version,
        engineStatus = Record.Status,
        engineOk = Record.Ok,
    };
}

internal static class EngineFloor
{
    private const string Os = "win";

    internal static string Normalize(string? raw)
    {
        var text = (raw ?? "").Trim();
        var space = text.IndexOf(' ');
        return space < 0 ? text : text[..space];
    }

    internal static EngineCheck Evaluate(
        Func<string?> getVersion,
        Func<string, string, int>? compare = null,
        Action<string>? log = null)
    {
        var found = "";
        var missing = false;
        try
        {
            found = Normalize(getVersion());
        }
        catch (Exception e)
        {
            missing = WebView2Runtime.IsRuntimeMissing(e);
            log?.Invoke($"engine floor: the runtime version could not be read ({e.GetType().Name}: {e.Message})");
        }

        var record = SsfwShell.EngineRecord(Os, found);
        var warning = missing ? "" : SsfwShell.EngineWarning(Os, found);
        CrossCheck(record, found, compare, log);
        return new EngineCheck(record, warning, missing);
    }

    private static void CrossCheck(
        SsfwEngineRecord record,
        string found,
        Func<string, string, int>? compare,
        Action<string>? log)
    {
        if (compare is null || found.Length == 0 || record.Floor == "unknown")
        {
            return;
        }

        try
        {
            var runtimeBelow = compare(found, record.Floor) < 0;
            var contractBelow = record.Status == "below";
            if (runtimeBelow != contractBelow)
            {
                log?.Invoke(
                    $"engine floor: the runtime comparer says below={runtimeBelow} for {found} against {record.Floor}, the contract says {record.Status}");
            }
        }
        catch (Exception e)
        {
            log?.Invoke($"engine floor: the runtime comparer failed ({e.GetType().Name}: {e.Message})");
        }
    }

    internal static EngineCheck EvaluateLive(Action<string>? log = null) =>
        Evaluate(
            static () => CoreWebView2Environment.GetAvailableBrowserVersionString(),
            static (a, b) => CoreWebView2Environment.CompareBrowserVersions(a, b),
            log);

    internal static string ProbeVerdict(string? scriptResult)
    {
        string? answer = null;
        try
        {
            answer = scriptResult is null ? null : System.Text.Json.JsonSerializer.Deserialize<string>(scriptResult);
        }
        catch (System.Text.Json.JsonException)
        {
        }

        return answer is null ? "unknown" : SsfwShell.EngineProbeVerdict(answer);
    }
}
