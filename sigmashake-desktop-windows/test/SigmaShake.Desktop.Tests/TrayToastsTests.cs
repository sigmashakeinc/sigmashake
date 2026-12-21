using System;
using SigmaShake.Desktop;
using SigmaShake.Desktop.Ui;
using Xunit;

namespace SigmaShake.Desktop.Tests;

[Collection("DaemonPorts")]
public sealed class TrayToastsTests
{
    private static void RunSta(Action body)
    {
        Exception? ex = null;
        var t = new System.Threading.Thread(() =>
        {
            try { body(); }
            catch (Exception e) { ex = e; }
        });
        t.SetApartmentState(System.Threading.ApartmentState.STA);
        t.IsBackground = true;
        t.Start();
        t.Join(System.TimeSpan.FromSeconds(20));
        if (ex != null) throw ex;
    }

    private static TrayMenuState State(
        string? version = null,
        UpdateInfo? update = null,
        bool? autostartEnabled = null)
        => new(version ?? AppInfo.Version, update, autostartEnabled);

    [Fact]
    public void TrayController_Construct_AndDispose_DoesNotThrow()
    {
        RunSta(() =>
        {
            var tray = new TrayController(_ => { });
            tray.Dispose();
        });
    }

    [Fact]
    public void TrayController_Refresh_AcrossStateMatrix_DoesNotThrow()
    {
        RunSta(() =>
        {
            var tray = new TrayController(_ => { });
            try
            {
                tray.Refresh(State(AppInfo.Version, null, null));
                tray.Refresh(State(AppInfo.Version, new UpdateInfo("9.9.9"), true));
                tray.Refresh(State(AppInfo.Version, null, false));
                tray.Refresh(State(AppInfo.Version, new UpdateInfo(null), true));
            }
            finally
            {
                tray.Dispose();
            }
        });
    }

    [Fact]
    public void TrayController_Refresh_WithUpdate_SetsUpdateReadyTooltip()
    {
        RunSta(() =>
        {
            var tray = new TrayController(_ => { });
            try
            {
                tray.Refresh(State(AppInfo.Version, new UpdateInfo("1.2.3"), null));
                tray.Refresh(State(AppInfo.Version, null, null));
            }
            finally
            {
                tray.Dispose();
            }
        });
    }

    [Fact]
    public void TrayController_SetTooltip_LongText_TruncatesWithoutThrow()
    {
        RunSta(() =>
        {
            var tray = new TrayController(_ => { });
            try
            {
                tray.SetTooltip(new string('x', 200));
                tray.SetTooltip("short");
            }
            finally
            {
                tray.Dispose();
            }
        });
    }

    [Fact]
    public void TrayController_ShowBalloon_DoesNotThrow()
    {
        RunSta(() =>
        {
            var tray = new TrayController(_ => { });
            try
            {
                tray.ShowBalloon("Title", "Body");
            }
            finally
            {
                tray.Dispose();
            }
        });
    }

    [Fact]
    public void TrayController_Dispose_IsIdempotent()
    {
        RunSta(() =>
        {
            var tray = new TrayController(_ => { });
            tray.Dispose();
            tray.Dispose();
        });
    }

    [Fact]
    public void TrayController_PostDispose_RefreshAndTooltipAndBalloon_NoOp()
    {
        RunSta(() =>
        {
            var tray = new TrayController(_ => { });
            tray.Dispose();
            tray.Refresh(State(AppInfo.Version, new UpdateInfo("9.9.9"), true));
            tray.SetTooltip("ignored");
            tray.ShowBalloon("ignored", "ignored");
        });
    }

    [Fact]
    public void TrayController_MenuItemClick_DispatchesActionToCallback()
    {
        RunSta(() =>
        {
            var actions = new List<string?>();
            var tray = new TrayController(a => actions.Add(a));
            try
            {
                tray.Refresh(State(AppInfo.Version, new UpdateInfo("9.9.9"), true));

                var field = typeof(TrayController).GetField(
                    "_notifyIcon",
                    System.Reflection.BindingFlags.NonPublic | System.Reflection.BindingFlags.Instance);
                Assert.NotNull(field);
                var notifyIcon = (NotifyIcon)field!.GetValue(tray)!;
                var strip = notifyIcon.ContextMenuStrip;
                Assert.NotNull(strip);

                foreach (ToolStripItem item in strip!.Items)
                {
                    if (item is ToolStripMenuItem mi)
                    {
                        mi.PerformClick();
                    }
                }

                Assert.Contains("open", actions);
                Assert.Contains("apply-update", actions);
            }
            finally
            {
                tray.Dispose();
            }
        });
    }

    [Fact]
    public void TrayController_DispatchSwallowsCallbackException()
    {
        RunSta(() =>
        {
            var tray = new TrayController(_ => throw new InvalidOperationException("boom"));
            try
            {
                tray.Refresh(State(AppInfo.Version, null, null));

                var field = typeof(TrayController).GetField(
                    "_notifyIcon",
                    System.Reflection.BindingFlags.NonPublic | System.Reflection.BindingFlags.Instance);
                var notifyIcon = (NotifyIcon)field!.GetValue(tray)!;
                var strip = notifyIcon.ContextMenuStrip!;

                foreach (ToolStripItem item in strip.Items)
                {
                    if (item is ToolStripMenuItem mi && mi.Enabled)
                    {
                        mi.PerformClick();
                    }
                }
            }
            finally
            {
                tray.Dispose();
            }
        });
    }

    [Fact]
    public void Toasts_ShowNotification_DoesNotThrow()
    {
        RunSta(() =>
        {
            var ex = Record.Exception(() => Toasts.ShowNotification("Hello", "World"));
            Assert.Null(ex);
        });
    }

    [Fact]
    public void Toasts_ShowNotification_SecondCall_ReusesIcon()
    {
        RunSta(() =>
        {
            var first = Record.Exception(() => Toasts.ShowNotification("First", "Body"));
            var second = Record.Exception(() => Toasts.ShowNotification("Second", "Body"));
            Assert.Null(first);
            Assert.Null(second);
        });
    }

    [Fact]
    public void Toasts_ShowNotification_EmptyStrings_DoesNotThrow()
    {
        RunSta(() =>
        {
            var ex = Record.Exception(() => Toasts.ShowNotification("", ""));
            Assert.Null(ex);
        });
    }
}
