using System.Linq;
using SigmaShake.Desktop.Ui;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class TrayComponentTests
{
    private static System.Collections.Generic.IEnumerable<TrayButton> Buttons(
        System.Collections.Generic.IEnumerable<TrayMenuItem> items)
        => items.OfType<TrayButton>();

    [Fact]
    public void TrayComponent_RichestState_HasNoConsecutiveDividers()
    {
        var state = new TrayMenuState(
            Version: "1.2.3",
            Update: new UpdateInfo("0.1.57"),
            AutostartEnabled: true,
            Protection: new ProtectionStatus(Present: true, Enabled: true, Status: "protected", ProtectedFileCount: 12),
            SsgUpdate: new SsgUpdateInfo("0.29.160"),
            MemoryProtection: new MemoryProtectionStatus(Present: true, Enabled: true, Status: "protected", ProtectedFileCount: 5));

        var items = Menus.BuildTrayMenu(state);

        Assert.NotEmpty(items);
        Assert.IsType<TrayButton>(items[0]);
        Assert.IsType<TrayButton>(items[^1]);
        for (int i = 1; i < items.Count; i++)
        {
            if (items[i] is TrayDivider && items[i - 1] is TrayDivider)
                Assert.Fail($"two consecutive dividers at index {i - 1}/{i}");
        }
    }

    [Fact]
    public void TrayComponent_OnlyOneProtectionBadge_StillEmitsSingleClosingDivider()
    {
        var items = Menus.BuildTrayMenu(new TrayMenuState(
            Version: "1.0.0",
            Update: null,
            AutostartEnabled: null,
            Protection: new ProtectionStatus(Present: true, Enabled: true, Status: "protected", ProtectedFileCount: 3),
            SsgUpdate: null,
            MemoryProtection: null));

        var cfgIdx = items.FindIndex(i => i is TrayButton b && b.Action == "config-guard");
        Assert.True(cfgIdx >= 0);
        Assert.IsType<TrayDivider>(items[cfgIdx + 1]);
        var open = Assert.IsType<TrayButton>(items[cfgIdx + 2]);
        Assert.Equal("open", open.Action);
    }

    [Fact]
    public void TrayComponent_EveryEnabledButtonHasAction_HeaderIsTheOnlyDisabledRow()
    {
        var items = Menus.BuildTrayMenu(new TrayMenuState(
            "1.0.0", new UpdateInfo("9.9.9"), true,
            new ProtectionStatus(Present: true, Enabled: true, Status: "attention", DriftOpenCount: 2),
            new SsgUpdateInfo("0.30.0"),
            new MemoryProtectionStatus(Present: true, Enabled: true, Status: "attention", DriftOpenCount: 1)));

        var disabled = Buttons(items).Where(b => !b.Enabled).ToList();
        var header = Assert.Single(disabled);
        Assert.Null(header.Action);
        Assert.StartsWith("SigmaShake Desktop v", header.Label);

        foreach (var b in Buttons(items).Where(b => b.Enabled))
        {
            Assert.NotNull(b.Action);
            Assert.Contains(b.Action!, Menus.KnownActions);
        }
    }

    [Fact]
    public void TrayComponent_BothBadgesAttention_RenderIndependentLabels()
    {
        var items = Menus.BuildTrayMenu(new TrayMenuState(
            "1.0.0", null, null,
            Protection: new ProtectionStatus(Present: true, Enabled: true, Status: "tamper", DriftCriticalOpen: 1),
            SsgUpdate: null,
            MemoryProtection: new MemoryProtectionStatus(Present: true, Enabled: true, Status: "attention", DriftOpenCount: 4)));

        var buttons = Buttons(items).ToList();
        var cfg = Assert.Single(buttons.Where(b => b.Action == "config-guard"));
        var mem = Assert.Single(buttons.Where(b => b.Action == "memory-guard"));
        Assert.Contains("tamper", cfg.Label);
        Assert.Contains("review", mem.Label);

        int cfgIdx = buttons.FindIndex(b => b.Action == "config-guard");
        int memIdx = buttons.FindIndex(b => b.Action == "memory-guard");
        int openIdx = buttons.FindIndex(b => b.Action == "open");
        Assert.Equal(cfgIdx + 1, memIdx);
        Assert.True(memIdx < openIdx);
    }

    [Theory]
    [InlineData("", false, 0)]
    [InlineData("disabled", false, 0)]
    [InlineData("tamper", true, 0)]
    [InlineData("attention", true, 1)]
    public void TrayComponent_BadgeIsNeverFakeGreen(string status, bool enabled, int criticalDrift)
    {
        var present = status.Length > 0;
        var cfg = new ProtectionStatus(Present: present, Enabled: enabled, Status: status, DriftCriticalOpen: criticalDrift);
        var mem = new MemoryProtectionStatus(Present: present, Enabled: enabled, Status: status, DriftCriticalOpen: criticalDrift);

        Assert.DoesNotContain("protected", cfg.BadgeLabel());
        Assert.DoesNotContain("protected", mem.BadgeLabel());
    }
}
