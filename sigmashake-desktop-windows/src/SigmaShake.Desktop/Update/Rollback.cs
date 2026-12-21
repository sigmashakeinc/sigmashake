using System.Text.Json;
using System.Text.Json.Serialization;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Update;

public sealed record RollbackState(
    [property: JsonPropertyName("previousVersion")] string PreviousVersion,
    [property: JsonPropertyName("retainedBinary")] string RetainedBinary,
    [property: JsonPropertyName("recordedAt")] string RecordedAt);

public enum RollbackOutcome
{
    WouldRestore,

    Restored,

    NoRollbackPoint,

    PrevBinaryMissing,

    StoreManaged,

    Failed,
}

public sealed record RollbackResult(RollbackOutcome Outcome, string Message, RollbackState? State)
{
    public int ExitCode => Outcome is RollbackOutcome.WouldRestore or RollbackOutcome.Restored ? 0 : 1;
}

public static class Rollback
{
    internal const string NoRollbackPointMessage =
        "no previous desktop version is retained; nothing to roll back to. " +
        "A rollback point is recorded automatically the next time an update is applied.";

    internal const string StoreManagedMessage =
        "desktop rollback is managed by the Microsoft Store; use the Store's " +
        "update history to change versions.";

    private static readonly JsonSerializerOptions JsonOptions = new()
    {
        WriteIndented = true,
        DefaultIgnoreCondition = JsonIgnoreCondition.Never,
    };

    internal static string StateDir() => Path.Combine(Paths.SigmashakeHome(), "desktop-update-state");

    public static string StatePath() => Path.Combine(StateDir(), "rollback.json");

    public static string PrevBinaryPath(string exePath) =>
        Path.Combine(Path.GetDirectoryName(exePath) ?? ".", "SigmaShakeDesktop.prev");

    internal static RollbackState? ParseState(string json)
    {
        try
        {
            return JsonSerializer.Deserialize<RollbackState>(json, JsonOptions);
        }
        catch
        {
            return null;
        }
    }

    internal static string SerializeState(RollbackState state) =>
        JsonSerializer.Serialize(state, JsonOptions);

    internal static string FormatWouldRestore(RollbackState state, string currentVersion) =>
        $"Would restore SigmaShake Desktop {state.PreviousVersion} (you have {currentVersion}). " +
        $"Retained at {state.RetainedBinary}, recorded {state.RecordedAt}.";

    internal static string FormatRestored(RollbackState state, string currentVersion) =>
        $"Restored SigmaShake Desktop {state.PreviousVersion} (you had {currentVersion}). " +
        $"Retained at {state.RetainedBinary}, recorded {state.RecordedAt}.";

    public static RollbackState? ReadState()
    {
        try
        {
            var path = StatePath();
            if (!File.Exists(path)) return null;
            return ParseState(File.ReadAllText(path));
        }
        catch
        {
            return null;
        }
    }

    internal static void WriteState(RollbackState state)
    {
        var path = StatePath();
        Directory.CreateDirectory(StateDir());
        var data = SerializeState(state);
        var tmp = $"{path}.{Environment.ProcessId}.tmp";
        try
        {
            File.WriteAllText(tmp, data);
            if (File.Exists(path)) File.Replace(tmp, path, null);
            else File.Move(tmp, path);
        }
        catch
        {
            try { File.WriteAllText(path, data); } catch { }
            try { if (File.Exists(tmp)) File.Delete(tmp); } catch { }
        }
    }

    public static bool TryRetainCurrentBinary(string exePath, string currentVersion, out string? error)
    {
        error = null;
        try
        {
            if (string.IsNullOrEmpty(exePath) || !File.Exists(exePath))
            {
                error = $"exe path missing or unreadable: {exePath}";
                return false;
            }

            var prevPath = PrevBinaryPath(exePath);
            var tmp = $"{prevPath}.{Environment.ProcessId}.tmp";
            File.Copy(exePath, tmp, overwrite: true);
            if (File.Exists(prevPath)) File.Delete(prevPath);
            File.Move(tmp, prevPath);

            WriteState(new RollbackState(currentVersion, prevPath, DateTime.UtcNow.ToString("O")));
            return true;
        }
        catch (Exception e)
        {
            error = e.Message;
            return false;
        }
    }

    public static RollbackResult Check(string currentVersion, bool packaged)
    {
        if (packaged)
        {
            return new RollbackResult(RollbackOutcome.StoreManaged, StoreManagedMessage, null);
        }

        var state = ReadState();
        if (state is null)
        {
            return new RollbackResult(RollbackOutcome.NoRollbackPoint, NoRollbackPointMessage, null);
        }
        if (string.IsNullOrEmpty(state.RetainedBinary) || !File.Exists(state.RetainedBinary))
        {
            return new RollbackResult(
                RollbackOutcome.PrevBinaryMissing,
                $"rollback state exists but the retained binary is missing at {state.RetainedBinary}.",
                state);
        }

        return new RollbackResult(RollbackOutcome.WouldRestore, FormatWouldRestore(state, currentVersion), state);
    }

    public static RollbackResult Perform(string exePath, string currentVersion, bool packaged)
    {
        var check = Check(currentVersion, packaged);
        if (check.Outcome != RollbackOutcome.WouldRestore)
        {
            return check;
        }

        var state = check.State!;
        string? renamedOld = null;
        try
        {
            if (string.IsNullOrEmpty(exePath))
            {
                return new RollbackResult(RollbackOutcome.Failed, "current executable path unavailable.", state);
            }

            renamedOld = $"{exePath}.rollback-old";
            try { if (File.Exists(renamedOld)) File.Delete(renamedOld); } catch { }
            File.Move(exePath, renamedOld);

            File.Copy(state.RetainedBinary, exePath, overwrite: true);

            return new RollbackResult(RollbackOutcome.Restored, FormatRestored(state, currentVersion), state);
        }
        catch (Exception e)
        {
            if (renamedOld is not null && File.Exists(renamedOld) && !File.Exists(exePath))
            {
                try { File.Move(renamedOld, exePath); renamedOld = null; } catch { }
            }
            return new RollbackResult(RollbackOutcome.Failed, $"rollback failed: {e.Message}", state);
        }
        finally
        {
            if (renamedOld is not null)
            {
                try { File.Delete(renamedOld); } catch { }
            }
        }
    }
}
