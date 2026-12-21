using System.Linq;
using SigmaShake.Desktop.Ui;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class PackagedLaneSuppressionTests
{

    private static UpdateInfo? UpdateSlot(bool isPackaged, bool updateReadyToApply, string? pendingVersion)
        => !isPackaged && updateReadyToApply ? new UpdateInfo(pendingVersion) : null;

    private static SsgUpdateInfo? SsgUpdateSlot(bool isPackaged, SsgUpdateInfo? raw)
        => isPackaged ? null : raw;

    private static bool? AutostartSlot(bool isPackaged, bool autostartEnabled)
        => isPackaged ? (bool?)null : autostartEnabled;

    private static IEnumerable<TrayButton> BuildButtons(
        UpdateInfo? update, SsgUpdateInfo? ssgUpdate, bool? autostartEnabled)
    {
        var state = new TrayMenuState(
            Version: "1.0.0",
            Update: update,
            AutostartEnabled: autostartEnabled,
            SsgUpdate: ssgUpdate);
        return Menus.BuildTrayMenu(state).OfType<TrayButton>();
    }

    [Fact]
    public void R01_Packaged_UpdateSlot_IsNull_EvenWhenUpdateReadyToApply()
    {
        var slot = UpdateSlot(isPackaged: true, updateReadyToApply: true, pendingVersion: "1.2.3");
        Assert.Null(slot);
    }

    [Fact]
    public void R01_Unpackaged_UpdateSlot_IsNonNull_WhenUpdateReady()
    {
        var slot = UpdateSlot(isPackaged: false, updateReadyToApply: true, pendingVersion: "1.2.3");
        Assert.NotNull(slot);
        Assert.Equal("1.2.3", slot!.Version);
    }

    [Fact]
    public void R01_Packaged_TrayMenu_OmitsShellUpdateRow()
    {
        var update = UpdateSlot(isPackaged: true, updateReadyToApply: true, pendingVersion: "1.2.3");
        var buttons = BuildButtons(update, ssgUpdate: null, autostartEnabled: null);
        Assert.DoesNotContain(buttons, b => b.Action == "apply-update");
    }

    [Fact]
    public void R01_Unpackaged_TrayMenu_EmitsShellUpdateRow()
    {
        var update = UpdateSlot(isPackaged: false, updateReadyToApply: true, pendingVersion: "1.2.3");
        var buttons = BuildButtons(update, ssgUpdate: null, autostartEnabled: null);
        Assert.Contains(buttons, b => b.Action == "apply-update");
    }

    [Fact]
    public void R01_Packaged_SsgUpdateSlot_IsNull_EvenWhenDaemonReportsUpdate()
    {
        var raw = new SsgUpdateInfo("0.29.160");
        var slot = SsgUpdateSlot(isPackaged: true, raw);
        Assert.Null(slot);
    }

    [Fact]
    public void R01_Unpackaged_SsgUpdateSlot_PassesThrough()
    {
        var raw = new SsgUpdateInfo("0.29.160");
        var slot = SsgUpdateSlot(isPackaged: false, raw);
        Assert.NotNull(slot);
        Assert.Equal("0.29.160", slot!.Version);
    }

    [Fact]
    public void R01_Packaged_TrayMenu_OmitsSsgUpdateRow()
    {
        var ssgUpdate = SsgUpdateSlot(isPackaged: true, new SsgUpdateInfo("0.29.160"));
        var buttons = BuildButtons(update: null, ssgUpdate, autostartEnabled: null);
        Assert.DoesNotContain(buttons, b => b.Action == "update-ssg");
    }

    [Fact]
    public void R01_Unpackaged_TrayMenu_EmitsSsgUpdateRow()
    {
        var ssgUpdate = SsgUpdateSlot(isPackaged: false, new SsgUpdateInfo("0.29.160"));
        var buttons = BuildButtons(update: null, ssgUpdate, autostartEnabled: null);
        Assert.Contains(buttons, b => b.Action == "update-ssg");
    }

    [Fact]
    public void R01_Packaged_BothUpdateRows_Absent_Simultaneously()
    {
        var update = UpdateSlot(isPackaged: true, updateReadyToApply: true, pendingVersion: "2.0.0");
        var ssgUpdate = SsgUpdateSlot(isPackaged: true, new SsgUpdateInfo("0.99.0"));
        var buttons = BuildButtons(update, ssgUpdate, autostartEnabled: null);
        Assert.DoesNotContain(buttons, b => b.Action == "apply-update");
        Assert.DoesNotContain(buttons, b => b.Action == "update-ssg");
    }

    [Fact]
    public void R07_Packaged_AutostartSlot_IsNull()
    {
        var slot = AutostartSlot(isPackaged: true, autostartEnabled: true);
        Assert.Null(slot);

        var slot2 = AutostartSlot(isPackaged: true, autostartEnabled: false);
        Assert.Null(slot2);
    }

    [Fact]
    public void R07_Unpackaged_AutostartSlot_PassesThrough()
    {
        var slotOn = AutostartSlot(isPackaged: false, autostartEnabled: true);
        Assert.True(slotOn);

        var slotOff = AutostartSlot(isPackaged: false, autostartEnabled: false);
        Assert.False(slotOff);
    }

    [Fact]
    public void R07_Packaged_TrayMenu_OmitsAutostartToggleRow()
    {
        var autostart = AutostartSlot(isPackaged: true, autostartEnabled: true);
        var buttons = BuildButtons(update: null, ssgUpdate: null, autostartEnabled: autostart);
        Assert.DoesNotContain(buttons, b => b.Action == "autostart-toggle");
    }

    [Fact]
    public void R07_Unpackaged_TrayMenu_EmitsAutostartToggleRow_WhenEnabled()
    {
        var autostart = AutostartSlot(isPackaged: false, autostartEnabled: true);
        var buttons = BuildButtons(update: null, ssgUpdate: null, autostartEnabled: autostart);
        Assert.Contains(buttons, b => b.Action == "autostart-toggle");
    }

    [Fact]
    public void R07_Unpackaged_TrayMenu_EmitsAutostartToggleRow_WhenDisabled()
    {
        var autostart = AutostartSlot(isPackaged: false, autostartEnabled: false);
        var buttons = BuildButtons(update: null, ssgUpdate: null, autostartEnabled: autostart);
        Assert.Contains(buttons, b => b.Action == "autostart-toggle");
    }

    [Fact]
    public void PackagedLane_AllThreeSuppressedAffordances_AbsentFromMenu()
    {
        var update = UpdateSlot(isPackaged: true, updateReadyToApply: true, pendingVersion: "3.0.0");
        var ssgUpdate = SsgUpdateSlot(isPackaged: true, new SsgUpdateInfo("0.99.0"));
        var autostart = AutostartSlot(isPackaged: true, autostartEnabled: true);

        var buttons = BuildButtons(update, ssgUpdate, autostart);

        Assert.DoesNotContain(buttons, b => b.Action == "apply-update");
        Assert.DoesNotContain(buttons, b => b.Action == "update-ssg");
        Assert.DoesNotContain(buttons, b => b.Action == "autostart-toggle");
    }

    [Fact]
    public void PackagedLane_CoreNavigationRows_StillPresent()
    {
        var update = UpdateSlot(isPackaged: true, updateReadyToApply: false, pendingVersion: null);
        var ssgUpdate = SsgUpdateSlot(isPackaged: true, null);
        var autostart = AutostartSlot(isPackaged: true, autostartEnabled: false);

        var buttons = BuildButtons(update, ssgUpdate, autostart).ToList();

        foreach (var action in new[] { "open", "quit", "privacy", "about" })
        {
            Assert.Contains(buttons, b => b.Action == action);
        }
    }

    [Fact]
    public void SsgUpdateSlot_NullRaw_UnpackagedAndPackaged_BothNull()
    {
        Assert.Null(SsgUpdateSlot(isPackaged: false, raw: null));
        Assert.Null(SsgUpdateSlot(isPackaged: true, raw: null));
    }

    [Fact]
    public void PackagedAutostartSkipReason_Packaged_ReturnsNonNullString()
    {
        var reason = StartupController.PackagedAutostartSkipReason(isPackaged: true);
        Assert.NotNull(reason);
        Assert.Contains("MSIX", reason);
        Assert.Contains("HKCU Run is virtualized", reason);
    }

    [Fact]
    public void PackagedAutostartSkipReason_Unpackaged_ReturnsNull()
    {
        var reason = StartupController.PackagedAutostartSkipReason(isPackaged: false);
        Assert.Null(reason);
    }
}
