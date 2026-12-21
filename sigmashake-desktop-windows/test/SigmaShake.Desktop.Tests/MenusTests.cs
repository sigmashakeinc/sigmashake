using System.Linq;
using SigmaShake.Desktop.Ui;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class MenusTests
{
    private static TrayMenuState State(
        string version = "0.1.0",
        UpdateInfo? update = null,
        bool? autostartEnabled = null,
        ProtectionStatus? protection = null,
        SsgUpdateInfo? ssgUpdate = null,
        MemoryProtectionStatus? memoryProtection = null)
        => new(version, update, autostartEnabled, protection, ssgUpdate, memoryProtection);

    private static UpdateInfo Update(string? version)
        => new(version);

    private static SsgUpdateInfo SsgUpdate(string? version)
        => new(version);

    private static IEnumerable<TrayButton> Buttons(IEnumerable<TrayMenuItem> items)
        => items.OfType<TrayButton>();

    [Fact]
    public void BuildTrayMenu_FirstRow_IsDisabledVersionHeader()
    {
        var items = Menus.BuildTrayMenu(State(version: "1.2.3"));

        var header = Assert.IsType<TrayButton>(items[0]);
        Assert.Equal("SigmaShake Desktop v1.2.3", header.Label);
        Assert.False(header.Enabled);
        Assert.Null(header.Action);

        Assert.IsType<TrayDivider>(items[1]);
    }

    [Fact]
    public void BuildTrayMenu_NoUpdate_OmitsUpdateRow()
    {
        var items = Menus.BuildTrayMenu(State(update: null));

        Assert.DoesNotContain(Buttons(items), b => b.Action == "apply-update");
    }

    [Fact]
    public void BuildTrayMenu_WithUpdate_EmitsApplyUpdateRow_AboveOpenDashboard()
    {
        var items = Menus.BuildTrayMenu(State(update: Update("0.1.57")));
        var buttons = Buttons(items).ToList();

        var update = Assert.Single(buttons.Where(b => b.Action == "apply-update"));
        Assert.Equal("Update v0.1.57 ready - Restart to apply", update.Label);

        var updateIdx = buttons.FindIndex(b => b.Action == "apply-update");
        var openIdx = buttons.FindIndex(b => b.Action == "open");
        Assert.True(updateIdx >= 0 && openIdx >= 0);
        Assert.True(updateIdx < openIdx);
    }

    [Fact]
    public void BuildTrayMenu_WithUpdate_NoVersionTag_OmitsVersionPrefix()
    {
        var items = Menus.BuildTrayMenu(State(update: Update(null)));

        var update = Assert.Single(Buttons(items).Where(b => b.Action == "apply-update"));
        Assert.Equal("Update ready - Restart to apply", update.Label);
    }

    [Fact]
    public void BuildTrayMenu_NoSsgUpdate_OmitsSsgUpdateRow()
    {
        var items = Menus.BuildTrayMenu(State(ssgUpdate: null));

        Assert.DoesNotContain(Buttons(items), b => b.Action == "update-ssg");
    }

    [Fact]
    public void BuildTrayMenu_WithSsgUpdate_EmitsRow_BetweenShellUpdateAndOpenDashboard()
    {
        var items = Menus.BuildTrayMenu(State(update: Update("0.1.57"), ssgUpdate: SsgUpdate("0.29.160")));
        var buttons = Buttons(items).ToList();

        var ssg = Assert.Single(buttons.Where(b => b.Action == "update-ssg"));
        Assert.Equal("SSG update available - v0.29.160", ssg.Label);

        var shellIdx = buttons.FindIndex(b => b.Action == "apply-update");
        var ssgIdx = buttons.FindIndex(b => b.Action == "update-ssg");
        var openIdx = buttons.FindIndex(b => b.Action == "open");
        Assert.True(shellIdx >= 0 && ssgIdx >= 0 && openIdx >= 0);
        Assert.True(shellIdx < ssgIdx);
        Assert.True(ssgIdx < openIdx);
    }

    [Fact]
    public void BuildTrayMenu_WithSsgUpdate_NoVersionTag_OmitsVersionSuffix()
    {
        var items = Menus.BuildTrayMenu(State(ssgUpdate: SsgUpdate(null)));

        var ssg = Assert.Single(Buttons(items).Where(b => b.Action == "update-ssg"));
        Assert.Equal("SSG update available", ssg.Label);
    }

    [Fact]
    public void BuildTrayMenu_AutostartNull_OmitsToggleRow()
    {
        var items = Menus.BuildTrayMenu(State(autostartEnabled: null));

        Assert.DoesNotContain(Buttons(items), b => b.Action == "autostart-toggle");
    }

    [Fact]
    public void BuildTrayMenu_AutostartEnabled_TogglesToDisableLabel()
    {
        var items = Menus.BuildTrayMenu(State(autostartEnabled: true));

        var toggle = Assert.Single(Buttons(items).Where(b => b.Action == "autostart-toggle"));
        Assert.Equal("Disable Start at Login", toggle.Label);
    }

    [Fact]
    public void BuildTrayMenu_AutostartDisabled_TogglesToEnableLabel()
    {
        var items = Menus.BuildTrayMenu(State(autostartEnabled: false));

        var toggle = Assert.Single(Buttons(items).Where(b => b.Action == "autostart-toggle"));
        Assert.Equal("Enable Start at Login", toggle.Label);
    }

    [Fact]
    public void BuildTrayMenu_EveryButtonAction_IsAKnownAction()
    {
        var items = Menus.BuildTrayMenu(State(update: Update("9.9.9"), autostartEnabled: true));

        foreach (var b in Buttons(items))
        {
            if (b.Action is null) continue;
            Assert.Contains(b.Action, Menus.KnownActions);
        }
    }

    [Fact]
    public void KnownActions_ContainsTheWindowsSubset_AndNoMacRoles()
    {
        var expected = new[]
        {
            "open", "workspace", "plugins", "reload", "wizard",
            "feedback", "logs", "site", "docs", "privacy", "about",
            "apply-update", "update-ssg", "config-guard", "memory-guard",
            "autostart-toggle", "pending-approval", "quit",
            "gpu-accel-toggle",
            "window-opacity-100", "window-opacity-80", "window-opacity-65",
            "window-opacity-50", "window-opacity-35",
            "rollback", "quit-and-stop", "change-governed-folder",
            "keep-sessions-toggle",
        };
        Assert.Equal(expected.OrderBy(a => a), Menus.KnownActions.OrderBy(a => a));

        foreach (var macRole in new[]
                 {
                     "new-window", "close-window", "minimize", "zoom", "toggle-devtools",
                 })
        {
            Assert.DoesNotContain(macRole, Menus.KnownActions);
        }
    }

    [Fact]
    public void BuildTrayMenu_EmitsPrivacyPolicyRow_DirectlyAfterSiteRow()
    {
        var items = Menus.BuildTrayMenu(State());
        var buttons = Buttons(items).ToList();

        var privacy = Assert.Single(buttons.Where(b => b.Action == "privacy"));
        Assert.Equal("Privacy Policy", privacy.Label);
        Assert.True(privacy.Enabled);

        var siteIdx = buttons.FindIndex(b => b.Action == "site");
        var privacyIdx = buttons.FindIndex(b => b.Action == "privacy");
        Assert.True(siteIdx >= 0);
        Assert.Equal(siteIdx + 1, privacyIdx);
    }

    [Fact]
    public void BuildTrayMenu_HasNoDeleteAccountRow_AndPrivacyIsFollowedByAbout()
    {
        var items = Menus.BuildTrayMenu(State());
        var buttons = Buttons(items).ToList();

        Assert.DoesNotContain(buttons, b => b.Action == "delete-account");
        Assert.DoesNotContain("delete-account", Menus.KnownActions);

        var privacyIdx = buttons.FindIndex(b => b.Action == "privacy");
        var aboutIdx = buttons.FindIndex(b => b.Action == "about");
        Assert.True(privacyIdx >= 0 && aboutIdx >= 0);
        Assert.Equal(privacyIdx + 1, aboutIdx);
    }

    [Fact]
    public void BuildTrayMenu_HasNoLicenseNorAccountNorSubscriptionRow()
    {
        foreach (var storeLane in new[] { false, true })
        {
            var buttons = Buttons(Menus.BuildTrayMenu(State() with { StoreLane = storeLane })).ToList();

            Assert.DoesNotContain(buttons, b => b.Action == "license" || b.Action == "account");
            Assert.DoesNotContain(buttons, b => b.Label.Contains("Subscription", StringComparison.OrdinalIgnoreCase));
            Assert.DoesNotContain(buttons, b => b.Label.Contains("Account", StringComparison.OrdinalIgnoreCase));
        }
    }

    [Fact]
    public void BuildTrayMenu_AllLabels_AreAsciiOnly()
    {
        foreach (var protection in new[]
        {
            new ProtectionStatus(Present: true, Enabled: true, Status: "protected", ProtectedFileCount: 12),
            new ProtectionStatus(Present: true, Enabled: true, Status: "attention", DriftOpenCount: 2),
            new ProtectionStatus(Present: true, Enabled: true, Status: "tamper", DriftCriticalOpen: 1),
            new ProtectionStatus(Present: true, Enabled: false, Status: "disabled"),
            new ProtectionStatus(),
        })
        {
            var items = Menus.BuildTrayMenu(
                State(update: Update("0.2.0"), autostartEnabled: true, protection: protection));

            foreach (var b in Buttons(items))
            {
                foreach (var ch in b.Label)
                {
                    Assert.True(
                        ch <= 0x7F,
                        $"non-ASCII char U+{(int)ch:X4} ('{ch}') in tray label \"{b.Label}\"");
                }
            }
        }
    }

    [Fact]
    public void BuildTrayMenu_NoProtection_OmitsProtectionRow()
    {
        var items = Menus.BuildTrayMenu(State(protection: null));
        Assert.DoesNotContain(Buttons(items), b => b.Action == "config-guard");
    }

    [Fact]
    public void BuildTrayMenu_Protected_EmitsRow_AboveOpenDashboard()
    {
        var p = new ProtectionStatus(Present: true, Enabled: true, Status: "protected", ProtectedFileCount: 12);
        var items = Menus.BuildTrayMenu(State(protection: p));
        var buttons = Buttons(items).ToList();

        var row = Assert.Single(buttons.Where(b => b.Action == "config-guard"));
        Assert.Contains("protected", row.Label);

        var rowIdx = buttons.FindIndex(b => b.Action == "config-guard");
        var openIdx = buttons.FindIndex(b => b.Action == "open");
        Assert.True(rowIdx >= 0 && openIdx >= 0 && rowIdx < openIdx);
    }

    [Fact]
    public void BuildTrayMenu_Tamper_RowSaysTamper()
    {
        var p = new ProtectionStatus(Present: true, Enabled: true, Status: "tamper", DriftCriticalOpen: 1, LastEventAt: 1);
        var items = Menus.BuildTrayMenu(State(protection: p));
        var row = Assert.Single(Buttons(items).Where(b => b.Action == "config-guard"));
        Assert.Contains("tamper", row.Label);
    }

    [Fact]
    public void ProtectionStatus_AbsentField_IsNeverGreen()
    {
        var p = new ProtectionStatus();
        Assert.False(p.Present);
        Assert.False(p.Enabled);
        Assert.False(p.IsTamper);
        Assert.DoesNotContain("protected", p.BadgeLabel());
        Assert.Contains("unknown", p.BadgeLabel());
    }

    [Fact]
    public void ProtectionStatus_Disabled_IsNotGreen()
    {
        var p = new ProtectionStatus(Present: true, Enabled: false, Status: "disabled");
        Assert.False(p.IsTamper);
        Assert.DoesNotContain("protected", p.BadgeLabel());
        Assert.Contains("off", p.BadgeLabel());
    }

    [Fact]
    public void ProtectionStatus_TamperByCriticalDrift()
    {
        var p = new ProtectionStatus(Present: true, Enabled: true, Status: "attention", DriftCriticalOpen: 1);
        Assert.True(p.IsTamper);
    }

    [Fact]
    public void ProtectionStatus_AttentionIsAmberNotTamper()
    {
        var p = new ProtectionStatus(Present: true, Enabled: true, Status: "attention", DriftOpenCount: 1);
        Assert.False(p.IsTamper);
        Assert.Contains("review", p.BadgeLabel());
    }

    [Fact]
    public void ProtectionStatus_TamperDedupGate_FiresOnce()
    {
        var snap = new ProtectionStatus(
            Present: true, Enabled: true, Status: "tamper", DriftCriticalOpen: 1, LastEventAt: 1781290999000);
        long lastNotified = -1;
        var fired = 0;
        foreach (var s in new[] { snap, snap, snap })
        {
            if (s.IsTamper && s.LastEventAt > lastNotified)
            {
                lastNotified = s.LastEventAt;
                fired++;
            }
        }
        Assert.Equal(1, fired);
    }

    [Fact]
    public void BuildTrayMenu_NoMemoryProtection_OmitsMemoryRow()
    {
        var items = Menus.BuildTrayMenu(State(memoryProtection: null));
        Assert.DoesNotContain(Buttons(items), b => b.Action == "memory-guard");
    }

    [Fact]
    public void BuildTrayMenu_MemoryProtected_EmitsRow_AfterConfigGuard_AboveOpenDashboard()
    {
        var cfg = new ProtectionStatus(Present: true, Enabled: true, Status: "protected", ProtectedFileCount: 12);
        var mem = new MemoryProtectionStatus(Present: true, Enabled: true, Status: "protected", ProtectedFileCount: 5);
        var items = Menus.BuildTrayMenu(State(protection: cfg, memoryProtection: mem));
        var buttons = Buttons(items).ToList();

        var row = Assert.Single(buttons.Where(b => b.Action == "memory-guard"));
        Assert.Contains("protected", row.Label);
        Assert.Contains("5 watched", row.Label);

        var cfgIdx = buttons.FindIndex(b => b.Action == "config-guard");
        var memIdx = buttons.FindIndex(b => b.Action == "memory-guard");
        var openIdx = buttons.FindIndex(b => b.Action == "open");
        Assert.True(cfgIdx >= 0 && memIdx == cfgIdx + 1 && memIdx < openIdx);
    }

    [Fact]
    public void BuildTrayMenu_MemoryTamper_RowSaysTamper()
    {
        var mem = new MemoryProtectionStatus(Present: true, Enabled: true, Status: "tamper", DriftCriticalOpen: 1, LastEventAt: 1);
        var items = Menus.BuildTrayMenu(State(memoryProtection: mem));
        var row = Assert.Single(Buttons(items).Where(b => b.Action == "memory-guard"));
        Assert.Contains("tamper", row.Label);
    }

    [Fact]
    public void MemoryProtectionStatus_AbsentField_IsNeverGreen()
    {
        var m = new MemoryProtectionStatus();
        Assert.False(m.Present);
        Assert.False(m.IsTamper);
        Assert.DoesNotContain("protected", m.BadgeLabel());
        Assert.Contains("unknown", m.BadgeLabel());
    }

    [Fact]
    public void MemoryProtectionStatus_AttentionIsAmberNotTamper()
    {
        var m = new MemoryProtectionStatus(Present: true, Enabled: true, Status: "attention", DriftOpenCount: 3);
        Assert.False(m.IsTamper);
        Assert.Contains("review", m.BadgeLabel());
    }

    [Fact]
    public void MemoryProtectionStatus_TamperByCriticalDrift_IsRed()
    {
        var m = new MemoryProtectionStatus(Present: true, Enabled: true, Status: "attention", DriftCriticalOpen: 1);
        Assert.True(m.IsTamper);
    }

    [Fact]
    public void BuildTrayMenu_UsesAsciiEllipsisAndHyphen_NotUnicode()
    {
        var items = Menus.BuildTrayMenu(State(update: Update("0.2.0"), autostartEnabled: true));
        var labels = string.Join("\n", Buttons(items).Select(b => b.Label));

        Assert.DoesNotContain('…', labels);
        Assert.DoesNotContain('·', labels);

        Assert.Contains(Buttons(items), b => b.Label == "Send Feedback...");
        Assert.Contains(Buttons(items), b => b.Label == "About SigmaShake Desktop...");
    }

    [Fact]
    public void PlanMainWindow_NoWindow_AlwaysCreates()
    {
        Assert.Equal("create", Menus.PlanMainWindow(hasWindow: false, path: ""));
        Assert.Equal("create", Menus.PlanMainWindow(hasWindow: false, path: "/plugins/workspace/"));
    }

    [Fact]
    public void PlanMainWindow_WindowExists_EmptyPath_Focuses()
    {
        Assert.Equal("focus", Menus.PlanMainWindow(hasWindow: true, path: ""));
    }

    [Fact]
    public void PlanMainWindow_WindowExists_NonEmptyPath_Navigates()
    {
        Assert.Equal("navigate", Menus.PlanMainWindow(hasWindow: true, path: "/plugins/workspace/?openFile=x"));
    }
}
