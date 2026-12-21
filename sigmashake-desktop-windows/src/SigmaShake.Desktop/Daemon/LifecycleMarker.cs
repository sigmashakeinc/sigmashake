using System.Text.Json;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Daemon;

internal static class LifecycleMarker
{
    internal const int SchemaVersion = 1;

    internal const string StateNormal = "NORMAL";
    internal const string StateQuiescing = "QUIESCING";
    internal const string StateRemoved = "REMOVED";
    internal const string StateReinstalling = "REINSTALLING";

    internal static string MarkerPath() => Path.Combine(Paths.SigmashakeHome(), "lifecycle.json");

    internal readonly record struct ReadResult(
        bool MayAdoptOrSpawn,
        bool FailClosed,
        string? State,
        string Message);

    private static ReadResult Normal() =>
        new(MayAdoptOrSpawn: true, FailClosed: false, State: StateNormal, Message: "");

    private static ReadResult FailClosedResult(string detail) =>
        new(
            MayAdoptOrSpawn: false,
            FailClosed: true,
            State: null,
            Message:
                "The SigmaShake lifecycle marker (lifecycle.json) is unreadable or corrupt " +
                $"({detail}). Run \"ssg doctor --fix\" to repair it, then relaunch SigmaShake Desktop.");

    private static ReadResult Blocked(string state, string message) =>
        new(MayAdoptOrSpawn: false, FailClosed: false, State: state, Message: message);

    internal static ReadResult ReadForAdoptSpawn()
    {
        string path = MarkerPath();
        string raw;
        try
        {
            raw = File.ReadAllText(path);
        }
        catch (FileNotFoundException)
        {
            return Normal();
        }
        catch (DirectoryNotFoundException)
        {
            return Normal();
        }
        catch (Exception e)
        {
            return FailClosedResult($"could not read marker: {e.Message}");
        }

        JsonDocument doc;
        try
        {
            doc = JsonDocument.Parse(raw);
        }
        catch (Exception e)
        {
            return FailClosedResult($"could not parse marker JSON: {e.Message}");
        }

        using (doc)
        {
            var root = doc.RootElement;
            if (root.ValueKind != JsonValueKind.Object)
            {
                return FailClosedResult("marker JSON is not an object");
            }

            int schemaVersion = 0;
            if (root.TryGetProperty("schema_version", out var sv))
            {
                if (sv.ValueKind == JsonValueKind.Number && sv.TryGetInt32(out var svVal))
                {
                    schemaVersion = svVal;
                }
                else
                {
                    return FailClosedResult("schema_version is not a number");
                }
            }
            if (schemaVersion <= 0 || schemaVersion > SchemaVersion)
            {
                return FailClosedResult($"unknown schema_version {schemaVersion}");
            }

            string? state = root.TryGetProperty("state", out var st) && st.ValueKind == JsonValueKind.String
                ? st.GetString()
                : null;

            switch (state)
            {
                case StateNormal:
                    return Normal();

                case StateQuiescing:
                    return Blocked(
                        StateQuiescing,
                        "SigmaShake governance is currently being uninstalled (lifecycle state QUIESCING). " +
                        "Refusing to start or adopt ssg until the uninstall finishes. If this uninstall was " +
                        "interrupted, run \"ssg doctor --fix\".");

                case StateRemoved:
                    return Blocked(
                        StateRemoved,
                        "SigmaShake governance was removed from this machine (lifecycle state REMOVED). " +
                        "Run \"ssg init\" to reinstall it before starting SigmaShake Desktop again.");

                case StateReinstalling:
                    return Blocked(
                        StateReinstalling,
                        "SigmaShake governance is currently being reinstalled (lifecycle state REINSTALLING). " +
                        "Refusing to start or adopt ssg until the reinstall finishes. If this reinstall was " +
                        "interrupted, run \"ssg doctor --fix\".");

                default:
                    return FailClosedResult($"unknown state \"{state}\"");
            }
        }
    }
}

public sealed class LifecycleBlockedException : Exception
{
    public string? State { get; }

    public bool FailClosed { get; }

    public LifecycleBlockedException(string? state, bool failClosed, string message)
        : base(message)
    {
        State = state;
        FailClosed = failClosed;
    }
}
