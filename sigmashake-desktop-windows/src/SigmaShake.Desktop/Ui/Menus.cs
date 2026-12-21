using Ssfw;
using SigmaShake.Desktop.Integration;

namespace SigmaShake.Desktop.Ui;

public abstract class TrayMenuItem
{
}

public sealed class TrayDivider : TrayMenuItem
{
}

public sealed class TrayButton : TrayMenuItem
{
    public string Label { get; set; } = "";
    public string? Action { get; set; }
    public bool Enabled { get; set; } = true;
}

public sealed record UpdateInfo(string? Version);

public sealed record SsgUpdateInfo(string? Version);

public sealed record ProtectionStatus(
    bool Present = false,
    bool Enabled = false,
    string Status = "",
    int ProtectedFileCount = 0,
    int DriftOpenCount = 0,
    int DriftCriticalOpen = 0,
    long LastEventAt = 0)
{
    public bool IsTamper =>
        Present && Enabled && (Status == "tamper" || DriftCriticalOpen > 0);

    public string BadgeLabel()
    {
        if (!Present) return "Config Guard: status unknown";
        if (!Enabled || Status == "disabled") return "Config Guard: off";
        if (Status == "tamper" || DriftCriticalOpen > 0) return "Config Guard: tamper detected";
        if (Status == "attention")
        {
            return DriftOpenCount > 0
                ? $"Config Guard: {DriftOpenCount} change(s) to review"
                : "Config Guard: changes to review";
        }
        if (Status == "stale") return "Config Guard: re-checking...";
        if (Status == "protected") return $"Config Guard: protected ({ProtectedFileCount} watched)";
        return "Config Guard: status unknown";
    }
}

public sealed record MemoryProtectionStatus(
    bool Present = false,
    bool Enabled = false,
    string Status = "",
    int ProtectedFileCount = 0,
    int DriftOpenCount = 0,
    int DriftCriticalOpen = 0,
    long LastEventAt = 0)
{
    public bool IsTamper =>
        Present && Enabled && (Status == "tamper" || DriftCriticalOpen > 0);

    public string BadgeLabel()
    {
        if (!Present) return "Memory Guard: status unknown";
        if (!Enabled || Status == "disabled") return "Memory Guard: off";
        if (Status == "tamper" || DriftCriticalOpen > 0) return "Memory Guard: tamper detected";
        if (Status == "attention")
        {
            return DriftOpenCount > 0
                ? $"Memory Guard: {DriftOpenCount} change(s) to review"
                : "Memory Guard: changes to review";
        }
        if (Status == "stale") return "Memory Guard: re-checking...";
        if (Status == "protected") return $"Memory Guard: protected ({ProtectedFileCount} watched)";
        return "Memory Guard: status unknown";
    }
}

public sealed record TrayMenuState(
    string Version,
    UpdateInfo? Update,
    bool? AutostartEnabled,
    ProtectionStatus? Protection = null,
    SsgUpdateInfo? SsgUpdate = null,
    MemoryProtectionStatus? MemoryProtection = null,
    int PendingCount = 0,
    bool? GpuAccelEnabled = null,
    double? WindowOpacity = null,
    bool OpacityLive = true,
    bool StoreLane = false,
    bool? KeepSessionsEnabled = null);

public sealed record OpacityPreset(int Percent, double Value, string Action);

public static class Menus
{
    public static readonly string[] KnownActions =
    {
        "open",
        "workspace",
        "plugins",
        "reload",
        "wizard",
        "feedback",
        "logs",
        "site",
        "docs",
        "privacy",
        "about",
        "apply-update",
        "pending-approval",
        "update-ssg",
        "config-guard",
        "memory-guard",
        "autostart-toggle",
        SsfwWire.Id(SsfwAction.GpuAccelToggle),
        SsfwWire.Id(SsfwAction.KeepSessionsToggle),
        SsfwWire.Id(SsfwAction.WindowOpacity100),
        SsfwWire.Id(SsfwAction.WindowOpacity80),
        SsfwWire.Id(SsfwAction.WindowOpacity65),
        SsfwWire.Id(SsfwAction.WindowOpacity50),
        SsfwWire.Id(SsfwAction.WindowOpacity35),
        SsfwWire.Id(SsfwAction.Rollback),
        "quit",
        SsfwWire.Id(SsfwAction.QuitAndStop),
        SsfwWire.Id(SsfwAction.ChangeGovernedFolder),
    };

    public static readonly IReadOnlyList<OpacityPreset> OpacityPresets = new[]
    {
        new OpacityPreset(100, 1.0, SsfwWire.Id(SsfwAction.WindowOpacity100)),
        new OpacityPreset(80, 0.8, SsfwWire.Id(SsfwAction.WindowOpacity80)),
        new OpacityPreset(65, 0.65, SsfwWire.Id(SsfwAction.WindowOpacity65)),
        new OpacityPreset(50, 0.5, SsfwWire.Id(SsfwAction.WindowOpacity50)),
        new OpacityPreset(35, 0.35, SsfwWire.Id(SsfwAction.WindowOpacity35)),
    };

    public static double? OpacityForAction(string? action)
    {
        foreach (var preset in OpacityPresets)
        {
            if (preset.Action == action)
            {
                return preset.Value;
            }
        }

        return null;
    }

    internal static string OpacityLabel(OpacityPreset preset, bool active, bool live)
    {
        var label = $"Window opacity {preset.Percent}%";
        if (!live)
        {
            label += " (restart required)";
        }

        return active ? "* " + label : label;
    }

    public static List<TrayMenuItem> BuildTrayMenu(TrayMenuState state)
    {
        var items = new List<TrayMenuItem>();

        items.Add(new TrayButton
        {
            Label = $"SigmaShake Desktop v{state.Version}",
            Enabled = false,
        });
        items.Add(new TrayDivider());

        if (state.Update is { } update)
        {
            var versionTag = string.IsNullOrEmpty(update.Version) ? "" : $"v{update.Version} ";
            items.Add(new TrayButton
            {
                Label = $"Update {versionTag}ready - Restart to apply",
                Action = "apply-update",
            });
            items.Add(new TrayDivider());
        }

        if (state.SsgUpdate is { } ssgUpdate)
        {
            var versionTag = string.IsNullOrEmpty(ssgUpdate.Version) ? "" : $" - v{ssgUpdate.Version}";
            items.Add(new TrayButton
            {
                Label = $"SSG update available{versionTag}",
                Action = "update-ssg",
            });
            items.Add(new TrayDivider());
        }

        if (state.PendingCount > 0)
        {
            items.Add(new TrayButton
            {
                Label = $"{state.PendingCount} pending approval{(state.PendingCount == 1 ? "" : "s")} - Open Dashboard",
                Action = "pending-approval",
            });
            items.Add(new TrayDivider());
        }

        if (state.Protection is { } protection)
        {
            items.Add(new TrayButton { Label = protection.BadgeLabel(), Action = "config-guard" });
        }

        if (state.MemoryProtection is { } memoryProtection)
        {
            items.Add(new TrayButton { Label = memoryProtection.BadgeLabel(), Action = "memory-guard" });
        }

        if (state.Protection is not null || state.MemoryProtection is not null)
        {
            items.Add(new TrayDivider());
        }

        items.Add(new TrayButton { Label = "Open Dashboard", Action = "open" });
        items.Add(new TrayButton { Label = "Open Workspace", Action = "workspace" });
        items.Add(new TrayButton { Label = "Open Plugins", Action = "plugins" });
        items.Add(new TrayButton { Label = "Reload Dashboard", Action = "reload" });
        items.Add(new TrayButton { Label = "First-run Wizard", Action = "wizard" });
        if (state.StoreLane)
        {
            items.Add(new TrayButton { Label = "Change Governed Folder...", Action = SsfwWire.Id(SsfwAction.ChangeGovernedFolder) });
        }

        if (state.AutostartEnabled is { } enabled)
        {
            items.Add(new TrayDivider());
            items.Add(new TrayButton
            {
                Label = enabled ? "Disable Start at Login" : "Enable Start at Login",
                Action = "autostart-toggle",
            });
        }

        if (state.KeepSessionsEnabled is { } keepSessions)
        {
            items.Add(new TrayButton
            {
                Label = KeepSessions.RowLabel(keepSessions),
                Action = SsfwWire.Id(SsfwAction.KeepSessionsToggle),
            });
        }

        if (state.GpuAccelEnabled is { } gpu)
        {
            items.Add(new TrayDivider());
            items.Add(new TrayButton
            {
                Label = gpu
                    ? "Disable GPU Acceleration (restart required)"
                    : "Enable GPU Acceleration (restart required)",
                Action = SsfwWire.Id(SsfwAction.GpuAccelToggle),
            });
        }

        if (state.WindowOpacity is { } opacity)
        {
            if (state.GpuAccelEnabled is null)
            {
                items.Add(new TrayDivider());
            }

            foreach (var preset in OpacityPresets)
            {
                var active = Math.Abs(opacity - preset.Value) < 1e-9;
                items.Add(new TrayButton
                {
                    Label = OpacityLabel(preset, active, state.OpacityLive),
                    Action = preset.Action,
                });
            }
        }

        items.Add(new TrayDivider());
        items.Add(new TrayButton { Label = "Send Feedback...", Action = "feedback" });
        items.Add(new TrayButton { Label = "View Logs", Action = "logs" });
        if (!state.StoreLane)
        {
            items.Add(new TrayButton { Label = "Roll Back to Previous Version...", Action = SsfwWire.Id(SsfwAction.Rollback) });
        }

        items.Add(new TrayButton { Label = "SigmaShake.com", Action = "site" });
        items.Add(new TrayButton { Label = "Privacy Policy", Action = "privacy" });
        items.Add(new TrayButton { Label = "About SigmaShake Desktop...", Action = "about" });
        items.Add(new TrayDivider());
        items.Add(new TrayButton { Label = "Quit", Action = "quit" });
        if (!state.StoreLane)
        {
            items.Add(new TrayButton { Label = "Quit and Stop SSG", Action = SsfwWire.Id(SsfwAction.QuitAndStop) });
        }

        return items;
    }

    public static string PlanMainWindow(bool hasWindow, string path)
    {
        if (!hasWindow)
        {
            return "create";
        }

        return !string.IsNullOrEmpty(path) ? "navigate" : "focus";
    }
}
