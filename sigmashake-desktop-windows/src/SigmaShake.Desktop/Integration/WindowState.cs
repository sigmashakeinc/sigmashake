using System.Collections.Concurrent;
using System.Text.Json;
using System.Text.Json.Serialization;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Integration;

public sealed record WindowFrame(int X, int Y, int Width, int Height);

public static class WindowState
{
    private sealed class PersistedStore
    {
        [JsonPropertyName("version")]
        public int Version { get; set; } = 1;

        [JsonPropertyName("windows")]
        public Dictionary<string, WindowFrame> Windows { get; set; } = new();
    }

    private static readonly JsonSerializerOptions JsonOpts = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.CamelCase,
        WriteIndented = true,
        DefaultIgnoreCondition = JsonIgnoreCondition.Never,
    };

    private static string StorePath() =>
        Path.Combine(Paths.SigmashakeHome(), "desktop-window-state.json");

    private static PersistedStore LoadStore()
    {
        var path = StorePath();
        if (!File.Exists(path))
            return new PersistedStore();
        try
        {
            var parsed = JsonSerializer.Deserialize<PersistedStore>(File.ReadAllText(path), JsonOpts);
            if (parsed is { Version: 1, Windows: not null })
                return new PersistedStore { Version = 1, Windows = parsed.Windows };
        }
        catch
        {
        }
        return new PersistedStore();
    }

    private static void SaveStore(PersistedStore store)
    {
        var path = StorePath();
        Directory.CreateDirectory(Path.GetDirectoryName(path)!);
        var data = JsonSerializer.Serialize(store, JsonOpts);
        var tmp = $"{path}.{Path.GetRandomFileName()}.tmp";
        try
        {
            File.WriteAllText(tmp, data);
            if (File.Exists(path))
                File.Replace(tmp, path, null);
            else
                File.Move(tmp, path);
        }
        catch
        {
            try
            {
                if (File.Exists(tmp))
                    File.Delete(tmp);
            }
            catch
            {
            }
            throw;
        }
    }

    private static bool IsValidFrame(WindowFrame? f) =>
        f is not null && f.Width >= 200 && f.Height >= 150;

    public static WindowFrame? LoadWindowFrame(string id)
    {
        var store = LoadStore();
        store.Windows.TryGetValue(id, out var frame);
        return IsValidFrame(frame) ? frame : null;
    }

    private static readonly ConcurrentDictionary<string, System.Threading.Timer> Pending = new();

    public static void SaveWindowFrame(string id, WindowFrame frame)
    {
        if (!IsValidFrame(frame))
            return;

        var timer = new System.Threading.Timer(_ => Flush(id, frame), null, 600, Timeout.Infinite);
        if (Pending.TryRemove(id, out var existing))
            existing.Dispose();
        Pending[id] = timer;
    }

    internal static bool IsFlushPending(string id) => Pending.ContainsKey(id);

    private static void Flush(string id, WindowFrame frame)
    {
        var store = LoadStore();
        store.Windows[id] = frame;
        try
        {
            SaveStore(store);
        }
        catch
        {
        }
        if (Pending.TryRemove(id, out var t))
            t.Dispose();
    }
}
