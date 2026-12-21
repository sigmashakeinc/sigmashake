using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using Xunit;

namespace SigmaShake.Desktop.Tests;

[Collection("DaemonPorts")]
public sealed class LiveDashboardPortTests
{
    private static void WithClearedPort(Action body)
    {
        using (TestEnv.EnterGate())
        {
            LiveDashboardPort.Clear();
            try
            {
                body();
            }
            finally
            {
                LiveDashboardPort.Clear();
            }
        }
    }

    [Fact]
    public void TryGet_Unknown_IsFailClosed()
    {
        WithClearedPort(() =>
        {
            Assert.False(LiveDashboardPort.TryGet(out var port));
            Assert.Equal(0, port);
            Assert.Null(LiveDashboardPort.Current);
        });
    }

    [Fact]
    public void NoPortFileFallback_UnknownUntilSetIsCalled_NeverInvents5599()
    {
        WithClearedPort(() =>
        {
            Assert.False(LiveDashboardPort.TryGet(out _));
            Assert.Null(LiveDashboardPort.Current);
            Assert.False(LiveDashboardPort.TryBuildLoopbackUrl("/", out var url));
            Assert.Equal("", url);

            LiveDashboardPort.Set(5599);
            Assert.Equal(5599, LiveDashboardPort.Current);
        });
    }

    [Fact]
    public void Set_ThenTryGet_ReturnsLivePort()
    {
        WithClearedPort(() =>
        {
            LiveDashboardPort.Set(5600);
            Assert.True(LiveDashboardPort.TryGet(out var port));
            Assert.Equal(5600, port);
            Assert.Equal(5600, LiveDashboardPort.Current);
        });
    }

    [Fact]
    public void Set_NonPositive_Clears()
    {
        WithClearedPort(() =>
        {
            LiveDashboardPort.Set(5601);
            LiveDashboardPort.Set(0);
            Assert.False(LiveDashboardPort.TryGet(out _));
            LiveDashboardPort.Set(5601);
            LiveDashboardPort.Set(-1);
            Assert.False(LiveDashboardPort.TryGet(out _));
        });
    }

    [Fact]
    public void TryBuildLoopbackUrl_Unknown_FailClosed_DoesNotInvent5599()
    {
        WithClearedPort(() =>
        {
            Assert.False(LiveDashboardPort.TryBuildLoopbackUrl("/", out var url));
            Assert.Equal("", url);
            Assert.DoesNotContain("5599", url);
        });
    }

    [Fact]
    public void TryBuildLoopbackUrl_LiveRemap_Uses5600NotStale5599()
    {
        WithClearedPort(() =>
        {
            LiveDashboardPort.Set(5600);
            Assert.True(LiveDashboardPort.TryBuildLoopbackUrl("/plugins", out var url));
            Assert.Equal("http://127.0.0.1:5600/plugins", url);
            Assert.DoesNotContain(":5599", url);
        });
    }

    [Fact]
    public void BuildLoopbackUrl_NormalizesPath()
    {
        Assert.Equal("http://127.0.0.1:5602/", LiveDashboardPort.BuildLoopbackUrl(5602, null));
        Assert.Equal("http://127.0.0.1:5602/", LiveDashboardPort.BuildLoopbackUrl(5602, ""));
        Assert.Equal("http://127.0.0.1:5602/audit", LiveDashboardPort.BuildLoopbackUrl(5602, "audit"));
        Assert.Equal("http://127.0.0.1:5602/audit", LiveDashboardPort.BuildLoopbackUrl(5602, "/audit"));
    }

    [Fact]
    public void SourceNeedsRemap_EmptySource_IsFalse()
    {
        Assert.False(LiveDashboardPort.SourceNeedsRemap(null, 5600));
        Assert.False(LiveDashboardPort.SourceNeedsRemap("", 5600));
    }

    [Fact]
    public void SourceNeedsRemap_Stale5599_AfterLive5600_IsTrue()
    {
        Assert.True(LiveDashboardPort.SourceNeedsRemap("http://127.0.0.1:5599/", 5600));
        Assert.True(LiveDashboardPort.SourceNeedsRemap("http://localhost:5599/plugins?token=x", 5600));
    }

    [Fact]
    public void SourceNeedsRemap_AlreadyOnLivePort_IsFalse()
    {
        Assert.False(LiveDashboardPort.SourceNeedsRemap("http://127.0.0.1:5600/", 5600));
        Assert.False(LiveDashboardPort.SourceNeedsRemap("http://localhost:5600/audit", 5600));
    }

    [Fact]
    public void SourceNeedsRemap_NonPositiveLive_IsFalse()
    {
        Assert.False(LiveDashboardPort.SourceNeedsRemap("http://127.0.0.1:5599/", 0));
        Assert.False(LiveDashboardPort.SourceNeedsRemap("http://127.0.0.1:5599/", -1));
    }

    [Fact]
    public void RemapSourceUrl_PreservesPathAndQuery()
    {
        var remapped = LiveDashboardPort.RemapSourceUrl(
            "http://127.0.0.1:5599/plugins/workspace/?openFile=x",
            5600);
        Assert.Equal("http://127.0.0.1:5600/plugins/workspace/?openFile=x", remapped);
    }

    [Fact]
    public void RemapSourceUrl_UnusableSource_FallsBackToRoot()
    {
        Assert.Equal("http://127.0.0.1:5600/", LiveDashboardPort.RemapSourceUrl(null, 5600));
        Assert.Equal("http://127.0.0.1:5600/", LiveDashboardPort.RemapSourceUrl("not-a-url", 5600));
    }

    [Fact]
    public void DaemonManager_ActiveDashboardPort_PublishesAndStopClears()
    {
        WithClearedPort(() =>
        {
            var mgr = new DaemonManager();
            mgr.ActiveDashboardPort = 5603;
            Assert.True(LiveDashboardPort.TryGet(out var port));
            Assert.Equal(5603, port);

            mgr.Stop(null);
            Assert.False(LiveDashboardPort.TryGet(out _));
            Assert.Null(mgr.ActiveDashboardPort);
        });
    }

    [Fact]
    public void DaemonManager_ActiveDashboardPort_NullClearsLive()
    {
        WithClearedPort(() =>
        {
            var mgr = new DaemonManager();
            mgr.ActiveDashboardPort = 5599;
            mgr.ActiveDashboardPort = null;
            Assert.False(LiveDashboardPort.TryGet(out _));
        });
    }
}
