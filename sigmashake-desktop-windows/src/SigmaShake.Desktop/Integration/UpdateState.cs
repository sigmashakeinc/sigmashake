using System.Text.Json;
using System.Text.Json.Serialization;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Integration;

public static class UpdateState
{
    private sealed class StateData
    {
        [JsonPropertyName("notifiedHash")]
        public string? NotifiedHash { get; set; }

        [JsonPropertyName("notifiedVersion")]
        public string? NotifiedVersion { get; set; }

        [JsonPropertyName("notifiedAt")]
        public string? NotifiedAt { get; set; }

        [JsonPropertyName("ssg_notifiedVersion")]
        public string? SsgNotifiedVersion { get; set; }

        [JsonPropertyName("ssg_notifiedAt")]
        public string? SsgNotifiedAt { get; set; }

        [JsonPropertyName("noticeShownIds")]
        public List<string>? NoticeShownIds { get; set; }
    }

    private const int MaxNoticeIds = 32;

    private static readonly JsonSerializerOptions JsonOpts = new()
    {
        WriteIndented = true,
        DefaultIgnoreCondition = JsonIgnoreCondition.Never,
    };

    private static string StatePath() =>
        Path.Combine(Paths.SigmashakeHome(), "desktop-update-state.json");

    private static StateData Load()
    {
        var path = StatePath();
        if (!File.Exists(path))
            return new StateData();
        try
        {
            var raw = JsonSerializer.Deserialize<StateData>(File.ReadAllText(path), JsonOpts);
            if (raw is null)
                return new StateData();
            return new StateData
            {
                NotifiedHash = raw.NotifiedHash,
                NotifiedVersion = raw.NotifiedVersion,
                NotifiedAt = raw.NotifiedAt,
                SsgNotifiedVersion = raw.SsgNotifiedVersion,
                SsgNotifiedAt = raw.SsgNotifiedAt,
                NoticeShownIds = raw.NoticeShownIds,
            };
        }
        catch
        {
            return new StateData();
        }
    }

    private static StateData Save(StateData next)
    {
        var path = StatePath();
        Directory.CreateDirectory(Path.GetDirectoryName(path)!);
        var data = JsonSerializer.Serialize(next, JsonOpts);
        var tmp = $"{path}.{Environment.ProcessId}.tmp";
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
                File.WriteAllText(path, data);
            }
            catch
            {
            }
            try
            {
                if (File.Exists(tmp))
                    File.Delete(tmp);
            }
            catch
            {
            }
        }
        return next;
    }

    public static void MarkNotified(string hash, string version)
    {
        var next = Load();
        next.NotifiedHash = hash;
        next.NotifiedVersion = version;
        next.NotifiedAt = DateTime.UtcNow.ToString("yyyy-MM-ddTHH:mm:ss.fffZ");
        Save(next);
    }

    public static bool AlreadyNotified(string hash)
    {
        if (string.IsNullOrEmpty(hash))
            return false;
        return Load().NotifiedHash == hash;
    }

    public static void MarkSsgNotified(string version)
    {
        var next = Load();
        next.SsgNotifiedVersion = version;
        next.SsgNotifiedAt = DateTime.UtcNow.ToString("yyyy-MM-ddTHH:mm:ss.fffZ");
        Save(next);
    }

    public static bool AlreadySsgNotified(string version)
    {
        if (string.IsNullOrEmpty(version))
            return false;
        return Load().SsgNotifiedVersion == version;
    }

    public static void MarkNoticeShown(string id)
    {
        if (string.IsNullOrEmpty(id))
            return;
        var next = Load();
        var ids = next.NoticeShownIds ?? new List<string>();
        if (!ids.Contains(id))
            ids.Add(id);
        if (ids.Count > MaxNoticeIds)
            ids.RemoveRange(0, ids.Count - MaxNoticeIds);
        next.NoticeShownIds = ids;
        Save(next);
    }

    public static bool NoticeAlreadyShown(string id)
    {
        if (string.IsNullOrEmpty(id))
            return false;
        return Load().NoticeShownIds?.Contains(id) == true;
    }
}
