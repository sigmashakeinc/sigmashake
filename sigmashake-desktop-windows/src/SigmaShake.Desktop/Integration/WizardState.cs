using System.Text.Json;
using System.Text.Json.Serialization;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Integration;

public sealed class WizardStateData
{
    [JsonPropertyName("profile")]
    public string? Profile { get; set; }

    [JsonPropertyName("agent")]
    public string? Agent { get; set; }

    [JsonPropertyName("authCompleted")]
    public bool? AuthCompleted { get; set; }

    [JsonPropertyName("setupCompleted")]
    public bool SetupCompleted { get; set; }

    [JsonPropertyName("termsAccepted")]
    [JsonIgnore(Condition = JsonIgnoreCondition.WhenWritingNull)]
    public bool? TermsAccepted { get; set; }

    [JsonPropertyName("termsVersion")]
    [JsonIgnore(Condition = JsonIgnoreCondition.WhenWritingNull)]
    public string? TermsVersion { get; set; }

    [JsonPropertyName("termsAcceptedAt")]
    [JsonIgnore(Condition = JsonIgnoreCondition.WhenWritingNull)]
    public string? TermsAcceptedAt { get; set; }
}

public static class WizardState
{
    private static readonly JsonSerializerOptions JsonOpts = new()
    {
        WriteIndented = true,
        DefaultIgnoreCondition = JsonIgnoreCondition.Never,
    };

    private static string StatePath() => Path.Combine(Paths.SigmashakeHome(), "wizard.json");

    private const string BackupSuffix = ".bak";

    public static WizardStateData Load()
    {
        var path = StatePath();
        if (!File.Exists(path))
            return Empty();

        var current = TryParse(path, out var corrupt);
        if (current is not null)
            return current;

        if (corrupt)
        {
            var backup = TryParse(path + BackupSuffix, out _);
            if (backup is not null)
            {
                Logging.Log("wizard-state: wizard.json is corrupt; restored the last known-good copy from wizard.json.bak");
                try
                {
                    File.Copy(path + BackupSuffix, path, overwrite: true);
                }
                catch
                {
                }
                return backup;
            }
        }

        return Empty();
    }

    private static WizardStateData? TryParse(string path, out bool corrupt)
    {
        corrupt = false;
        string text;
        try
        {
            if (!File.Exists(path))
                return null;
            text = File.ReadAllText(path);
        }
        catch
        {
            return null;
        }

        try
        {
            var raw = JsonSerializer.Deserialize<WizardStateData>(text, JsonOpts);
            if (raw is null)
            {
                corrupt = true;
                return null;
            }
            return new WizardStateData
            {
                Profile = raw.Profile,
                Agent = raw.Agent,
                AuthCompleted = raw.AuthCompleted,
                SetupCompleted = raw.SetupCompleted,
                TermsAccepted = raw.TermsAccepted,
                TermsVersion = raw.TermsVersion,
                TermsAcceptedAt = raw.TermsAcceptedAt,
            };
        }
        catch
        {
            corrupt = true;
            return null;
        }
    }

    private static void RefreshBackup(string path)
    {
        try
        {
            if (TryParse(path, out _) is not null)
                File.Copy(path, path + BackupSuffix, overwrite: true);
        }
        catch
        {
        }
    }

    public static WizardStateData Save(Action<WizardStateData> patch)
    {
        var next = Load();
        patch(next);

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
            RefreshBackup(path);
        }
        catch
        {
            try
            {
                File.WriteAllText(path, data);
                RefreshBackup(path);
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

    public static bool IsComplete() => Load().SetupCompleted;

    private static WizardStateData Empty() => new()
    {
        Profile = null,
        Agent = null,
        AuthCompleted = null,
        SetupCompleted = false,
    };
}
