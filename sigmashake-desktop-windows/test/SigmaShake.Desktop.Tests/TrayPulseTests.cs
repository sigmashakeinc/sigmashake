using System;
using System.Drawing;
using System.Reflection;
using SigmaShake.Desktop.Ui;
using Xunit;

namespace SigmaShake.Desktop.Tests;

[Collection("DaemonPorts")]
public sealed class TrayPulseTests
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
        t.Join(TimeSpan.FromSeconds(20));
        if (ex != null) throw ex;
    }

    private static NotifyIcon NotifyIconOf(TrayController tray) =>
        (NotifyIcon)typeof(TrayController)
            .GetField("_notifyIcon", BindingFlags.NonPublic | BindingFlags.Instance)!
            .GetValue(tray)!;

    private static Icon NormalIconOf(TrayController tray) =>
        (Icon)typeof(TrayController)
            .GetField("_normalIcon", BindingFlags.NonPublic | BindingFlags.Instance)!
            .GetValue(tray)!;

    private static Icon AttentionIconOf(TrayController tray) =>
        (Icon)typeof(TrayController)
            .GetField("_attentionIcon", BindingFlags.NonPublic | BindingFlags.Instance)!
            .GetValue(tray)!;

    private static object? PulseTimerOf(TrayController tray) =>
        typeof(TrayController)
            .GetField("_pulseTimer", BindingFlags.NonPublic | BindingFlags.Instance)!
            .GetValue(tray);

    private static void TickPulse(TrayController tray) =>
        typeof(TrayController)
            .GetMethod("OnPulseTick", BindingFlags.NonPublic | BindingFlags.Instance)!
            .Invoke(tray, null);

    [Theory]
    [InlineData(0, false)]
    [InlineData(-1, false)]
    [InlineData(1, true)]
    [InlineData(7, true)]
    public void ShouldPulse_OnlyWhenPendingPositive(int count, bool expected)
    {
        Assert.Equal(expected, TrayPulse.ShouldPulse(count));
    }

    [Fact]
    public void ShouldPulse_ZeroToPositive_Starts_And_PositiveToZero_Stops()
    {
        Assert.False(TrayPulse.ShouldPulse(0));
        Assert.True(TrayPulse.ShouldPulse(3));
        Assert.True(TrayPulse.ShouldPulse(1));
        Assert.False(TrayPulse.ShouldPulse(0));
    }

    [Theory]
    [InlineData(true, true, true)]
    [InlineData(true, false, false)]
    [InlineData(false, true, false)]
    [InlineData(false, false, false)]
    public void ShowsRed_TruthTable(bool pulseEnabled, bool phaseIsRedTick, bool expected)
    {
        Assert.Equal(expected, TrayPulse.ShowsRed(pulseEnabled, phaseIsRedTick));
    }

    [Fact]
    public void ShowsRed_AlternatesAcrossPhases_WhileEnabled()
    {
        bool phase = false;
        var seq = new bool[4];
        for (int i = 0; i < seq.Length; i++)
        {
            phase = !phase;
            seq[i] = TrayPulse.ShowsRed(pulseEnabled: true, phaseIsRedTick: phase);
        }
        Assert.Equal(new[] { true, false, true, false }, seq);
    }

    [Fact]
    public void TrayController_Construct_HasDistinctNormalAndAttentionIcons()
    {
        RunSta(() =>
        {
            var tray = new TrayController(_ => { });
            try
            {
                var normal = NormalIconOf(tray);
                var attention = AttentionIconOf(tray);
                Assert.NotNull(normal);
                Assert.NotNull(attention);
                Assert.NotSame(normal, attention);
                Assert.Same(normal, NotifyIconOf(tray).Icon);
            }
            finally
            {
                tray.Dispose();
            }
        });
    }

    [Fact]
    public void SetPulsing_True_StartsTimer_AndShowsAttentionIconOnFirstFrame()
    {
        RunSta(() =>
        {
            var tray = new TrayController(_ => { });
            try
            {
                tray.SetPulsing(true);

                Assert.NotNull(PulseTimerOf(tray));
                Assert.Same(AttentionIconOf(tray), NotifyIconOf(tray).Icon);
            }
            finally
            {
                tray.Dispose();
            }
        });
    }

    [Fact]
    public void Pulse_Tick_Alternates_AttentionAndNormal()
    {
        RunSta(() =>
        {
            var tray = new TrayController(_ => { });
            try
            {
                tray.SetPulsing(true);
                Assert.Same(AttentionIconOf(tray), NotifyIconOf(tray).Icon);

                TickPulse(tray);
                Assert.Same(NormalIconOf(tray), NotifyIconOf(tray).Icon);
                TickPulse(tray);
                Assert.Same(AttentionIconOf(tray), NotifyIconOf(tray).Icon);
            }
            finally
            {
                tray.Dispose();
            }
        });
    }

    [Fact]
    public void SetPulsing_False_StopsTimer_AndRestoresNormalIcon()
    {
        RunSta(() =>
        {
            var tray = new TrayController(_ => { });
            try
            {
                tray.SetPulsing(true);
                Assert.NotNull(PulseTimerOf(tray));
                Assert.Same(AttentionIconOf(tray), NotifyIconOf(tray).Icon);

                tray.SetPulsing(false);

                Assert.Null(PulseTimerOf(tray));
                Assert.Same(NormalIconOf(tray), NotifyIconOf(tray).Icon);
            }
            finally
            {
                tray.Dispose();
            }
        });
    }

    [Fact]
    public void SetPulsing_True_IsIdempotent_DoesNotReplaceTimer()
    {
        RunSta(() =>
        {
            var tray = new TrayController(_ => { });
            try
            {
                tray.SetPulsing(true);
                var first = PulseTimerOf(tray);
                Assert.NotNull(first);

                tray.SetPulsing(true);
                Assert.Same(first, PulseTimerOf(tray));
            }
            finally
            {
                tray.Dispose();
            }
        });
    }

    [Fact]
    public void SetPulsing_False_WhenNotPulsing_IsNoOp()
    {
        RunSta(() =>
        {
            var tray = new TrayController(_ => { });
            try
            {
                tray.SetPulsing(false);
                Assert.Null(PulseTimerOf(tray));
                Assert.Same(NormalIconOf(tray), NotifyIconOf(tray).Icon);
            }
            finally
            {
                tray.Dispose();
            }
        });
    }

    [Fact]
    public void Dispose_WhilePulsing_TearsDownTimer()
    {
        RunSta(() =>
        {
            var tray = new TrayController(_ => { });
            tray.SetPulsing(true);
            Assert.NotNull(PulseTimerOf(tray));

            tray.Dispose();
            Assert.Null(PulseTimerOf(tray));
        });
    }

    [Fact]
    public void SetPulsing_AfterDispose_IsNoOp()
    {
        RunSta(() =>
        {
            var tray = new TrayController(_ => { });
            tray.Dispose();

            tray.SetPulsing(true);
            Assert.Null(PulseTimerOf(tray));
            tray.SetPulsing(false);
            Assert.Null(PulseTimerOf(tray));
        });
    }
}
