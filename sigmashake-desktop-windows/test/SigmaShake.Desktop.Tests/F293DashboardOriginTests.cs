using System;
using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

[Collection("DaemonPorts")]
public sealed class F293DashboardOriginTests
{
    private const int P = 5601;

    private static void WithPort(int? live, Action body, int? revoked = null)
    {
        using (TestEnv.EnterGate())
        {
            try
            {
                LiveDashboardPort.ClearRevoked();
                LiveDashboardPort.Clear();
                if (live is { } l) LiveDashboardPort.Set(l);
                if (revoked is { } r) LiveDashboardPort.Revoke(r);
                body();
            }
            finally
            {
                LiveDashboardPort.ClearRevoked();
                LiveDashboardPort.Clear();
            }
        }
    }

    [Theory]
    [InlineData("http://127.0.0.1:5601/plugins?x=1", 5601)]
    [InlineData("http://localhost:5602/", 5602)]
    [InlineData("HTTP://127.0.0.1:5603", 5603)]
    [InlineData("https://127.0.0.1:5601/", null)]
    [InlineData("http://example.com:5601/", null)]
    [InlineData("http://127.0.0.1.evil.example:5601/", null)]
    [InlineData("about:blank", null)]
    [InlineData("", null)]
    [InlineData(null, null)]
    [InlineData("/relative", null)]
    public void F293_LoopbackPort_Table(string? url, int? expected) =>
        Assert.Equal(expected, DashboardOriginPolicy.LoopbackPort(url));

    [Fact]
    public void F293_MayCarryToken_OnlyForTheLivePort()
    {
        WithPort(P, () =>
        {
            Assert.True(DashboardOriginPolicy.MayCarryToken("http://127.0.0.1:5601/x"));
            Assert.False(DashboardOriginPolicy.MayCarryToken("http://127.0.0.1:5602/x"));
            Assert.False(DashboardOriginPolicy.MayCarryToken("https://app.sigmashake.local/"));
            Assert.False(DashboardOriginPolicy.MayCarryToken("http://example.com:5601/x"));
            Assert.False(DashboardOriginPolicy.MayCarryToken("https://127.0.0.1:5601/x"));
            Assert.False(DashboardOriginPolicy.MayCarryToken("http://127.0.0.1.evil.example:5601/x"));
            Assert.False(DashboardOriginPolicy.MayCarryToken("about:blank"));
            Assert.False(DashboardOriginPolicy.MayCarryToken(null));
        });
        WithPort(null, () => Assert.False(DashboardOriginPolicy.MayCarryToken("http://127.0.0.1:5601/x")));
        WithPort(P, () => Assert.False(DashboardOriginPolicy.MayCarryToken("http://127.0.0.1:5601/x")), revoked: P);
    }

    [Fact]
    public void F293_DecideReload_SourceOnTheLivePort_NavigatesToIt()
    {
        WithPort(P, () =>
        {
            var d = DashboardOriginPolicy.DecideReload("http://127.0.0.1:5601/plugins?tab=2");
            Assert.Equal(DashboardReloadAction.Navigate, d.Action);
            Assert.Equal("http://127.0.0.1:5601/plugins?tab=2", d.Url);
        });
    }

    [Fact]
    public void F293_DecideReload_SourceOnAnotherPort_RemapsToTheLivePort_KeepingThePath()
    {
        WithPort(5602, () =>
        {
            var d = DashboardOriginPolicy.DecideReload("http://127.0.0.1:5601/plugins?tab=2");
            Assert.Equal(DashboardReloadAction.Navigate, d.Action);
            Assert.Equal("http://127.0.0.1:5602/plugins?tab=2", d.Url);
        });
    }

    [Fact]
    public void F293_DecideReload_SourceOnARevokedPort_Leaves_NoUrl_NoToken()
    {
        WithPort(null, () =>
        {
            Assert.False(LiveDashboardPort.TryResolve(P, out _));
            var d = DashboardOriginPolicy.DecideReload("http://127.0.0.1:5601/x");
            Assert.Equal(DashboardReloadAction.Leave, d.Action);
            Assert.Null(d.Url);
            Assert.False(DashboardOriginPolicy.MayCarryToken("http://127.0.0.1:5601/x"));
        }, revoked: P);
    }

    [Fact]
    public void F293_DecideReload_RevokedPortWithAnotherLivePort_RemapsAwayFromTheRevokedOne()
    {
        WithPort(5602, () =>
        {
            var d = DashboardOriginPolicy.DecideReload("http://127.0.0.1:5601/x");
            Assert.Equal(DashboardReloadAction.Navigate, d.Action);
            Assert.Equal("http://127.0.0.1:5602/x", d.Url);
        }, revoked: P);
    }

    [Fact]
    public void F293_DecideReload_NoLivePortYet_Leaves()
    {
        WithPort(null, () =>
            Assert.Equal(DashboardReloadAction.Leave, DashboardOriginPolicy.DecideReload("http://127.0.0.1:5601/x").Action));
    }

    [Theory]
    [InlineData("")]
    [InlineData(null)]
    [InlineData("about:blank")]
    [InlineData("https://app.sigmashake.local/setup")]
    public void F293_DecideReload_NotALoopbackDashboardUrl_ReloadsPlain(string? source)
    {
        WithPort(null, () =>
        {
            var d = DashboardOriginPolicy.DecideReload(source);
            Assert.Equal(DashboardReloadAction.ReloadPlain, d.Action);
            Assert.Null(d.Url);
        }, revoked: P);
    }

    [Theory]
    [InlineData("http://127.0.0.1:5601/x", 5601, true)]
    [InlineData("http://localhost:5601/", 5601, true)]
    [InlineData("http://127.0.0.1:5602/x", 5601, false)]
    [InlineData("about:blank", 5601, false)]
    [InlineData(null, 5601, false)]
    [InlineData("http://127.0.0.1:5601/x", 0, false)]
    public void F293_MustLeave_Table(string? source, int revokedPort, bool expected) =>
        Assert.Equal(expected, DashboardOriginPolicy.MustLeave(source, revokedPort));

    [Fact]
    public void F293_TryGet_SkipsARevokedPort_EvenIfItIsPublishedAgain()
    {
        WithPort(null, () =>
        {
            LiveDashboardPort.Set(P);
            Assert.False(LiveDashboardPort.TryGet(out var port));
            Assert.Equal(0, port);
            Assert.Null(LiveDashboardPort.Current);
            Assert.False(LiveDashboardPort.TryBuildLoopbackUrl("/x", out _));
        }, revoked: P);
    }

    [Theory]
    [InlineData("about:blank", true)]
    [InlineData("ABOUT:BLANK", true)]
    [InlineData("about:blank#x", false)]
    [InlineData("about:srcdoc", false)]
    [InlineData("data:text/html,<b>x</b>", false)]
    [InlineData("javascript:alert(1)", false)]
    [InlineData("http://127.0.0.1:5601/", false)]
    [InlineData(null, false)]
    public void F293_UrlPolicy_IsBlankPage_Table(string? url, bool expected) =>
        Assert.Equal(expected, UrlPolicy.IsBlankPage(url));

    private sealed class Fakes
    {
        public string? Source;
        public int Leaves;
        public readonly System.Collections.Generic.List<string> Recoveries = new();
        public int UiRuns;

        public PortRevokeReactor Reactor() => new(
            runOnUi: a => { UiRuns++; a(); },
            windowSource: () => Source,
            leaveOrigin: () => Leaves++,
            recoverStartup: Recoveries.Add);
    }

    [Fact]
    public void F293_Reactor_PortRevoked_WindowOnThatPort_Leaves_AndRecovers()
    {
        var f = new Fakes { Source = "http://127.0.0.1:5601/plugins" };
        f.Reactor().OnPortRevoked(5601);
        Assert.Equal(1, f.Leaves);
        Assert.Equal(new[] { "port revoked" }, f.Recoveries);
        Assert.Equal(1, f.UiRuns);
    }

    [Theory]
    [InlineData("http://127.0.0.1:5602/plugins")]
    [InlineData("about:blank")]
    [InlineData(null)]
    public void F293_Reactor_PortRevoked_WindowElsewhere_DoesNotLeave_ButRecovers(string? source)
    {
        var f = new Fakes { Source = source };
        f.Reactor().OnPortRevoked(5601);
        Assert.Equal(0, f.Leaves);
        Assert.Equal(new[] { "port revoked" }, f.Recoveries);
    }

    [Fact]
    public void F293_Reactor_NoLivePort_LoopbackWindowLeaves_AndRecovers_WithTheReason()
    {
        var f = new Fakes { Source = "http://localhost:5603/" };
        f.Reactor().OnNoLivePort("ReloadMainWindow");
        Assert.Equal(1, f.Leaves);
        Assert.Equal(new[] { "ReloadMainWindow" }, f.Recoveries);

        var blank = new Fakes { Source = "about:blank" };
        blank.Reactor().OnNoLivePort("ReloadMainWindow");
        Assert.Equal(0, blank.Leaves);
        Assert.Single(blank.Recoveries);
    }

    [Fact]
    public void F293_TheBlankPage_IsTheOnlyLocalTargetOfALeave()
    {
        Assert.True(UrlPolicy.IsBlankPage(DashboardOriginPolicy.BlankUrl));
        Assert.DoesNotContain("<", DashboardOriginPolicy.ReconnectingText);
    }
}
