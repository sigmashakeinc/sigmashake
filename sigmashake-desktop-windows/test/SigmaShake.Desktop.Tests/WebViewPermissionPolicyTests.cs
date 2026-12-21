using Microsoft.Web.WebView2.Core;
using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class WebViewPermissionPolicyTests
{
    private const int DashboardPort = 5599;

    [Fact]
    public void Decide_Notifications_Loopback127_CorrectPort_IsAllow()
    {
        var uri = new Uri($"http://127.0.0.1:{DashboardPort}/");
        var result = WebViewPermissionPolicy.Decide(
            CoreWebView2PermissionKind.Notifications, uri, DashboardPort);
        Assert.Equal(CoreWebView2PermissionState.Allow, result);
    }

    [Fact]
    public void Decide_Notifications_Localhost_CorrectPort_IsAllow()
    {
        var uri = new Uri($"http://localhost:{DashboardPort}/notifications");
        var result = WebViewPermissionPolicy.Decide(
            CoreWebView2PermissionKind.Notifications, uri, DashboardPort);
        Assert.Equal(CoreWebView2PermissionState.Allow, result);
    }

    [Theory]
    [InlineData(5600)]
    [InlineData(5603)]
    public void Decide_Notifications_CorrectPort_NonDefaultPorts_IsAllow(int port)
    {
        var uri = new Uri($"http://127.0.0.1:{port}/");
        var result = WebViewPermissionPolicy.Decide(
            CoreWebView2PermissionKind.Notifications, uri, port);
        Assert.Equal(CoreWebView2PermissionState.Allow, result);
    }

    [Fact]
    public void Decide_Notifications_WrongPort_IsDefault()
    {
        var uri = new Uri("http://127.0.0.1:80/");
        var result = WebViewPermissionPolicy.Decide(
            CoreWebView2PermissionKind.Notifications, uri, DashboardPort);
        Assert.Equal(CoreWebView2PermissionState.Default, result);
    }

    [Fact]
    public void Decide_Notifications_DifferentPort_IsDefault()
    {
        var uri = new Uri($"http://127.0.0.1:{DashboardPort + 1}/");
        var result = WebViewPermissionPolicy.Decide(
            CoreWebView2PermissionKind.Notifications, uri, DashboardPort);
        Assert.Equal(CoreWebView2PermissionState.Default, result);
    }

    [Fact]
    public void Decide_Notifications_HttpsScheme_IsDefault()
    {
        var uri = new Uri($"https://127.0.0.1:{DashboardPort}/");
        var result = WebViewPermissionPolicy.Decide(
            CoreWebView2PermissionKind.Notifications, uri, DashboardPort);
        Assert.Equal(CoreWebView2PermissionState.Default, result);
    }

    [Fact]
    public void Decide_Notifications_ExternalHost_IsDefault()
    {
        var uri = new Uri("http://example.com/");
        var result = WebViewPermissionPolicy.Decide(
            CoreWebView2PermissionKind.Notifications, uri, DashboardPort);
        Assert.Equal(CoreWebView2PermissionState.Default, result);
    }

    [Fact]
    public void Decide_Notifications_SuffixSpoofHost_IsDefault()
    {
        var uri = new Uri($"http://127.0.0.1.evil.example:{DashboardPort}/");
        var result = WebViewPermissionPolicy.Decide(
            CoreWebView2PermissionKind.Notifications, uri, DashboardPort);
        Assert.Equal(CoreWebView2PermissionState.Default, result);
    }

    [Fact]
    public void Decide_Notifications_NullUri_IsDefault()
    {
        var result = WebViewPermissionPolicy.Decide(
            CoreWebView2PermissionKind.Notifications, null, DashboardPort);
        Assert.Equal(CoreWebView2PermissionState.Default, result);
    }

    [Theory]
    [InlineData(CoreWebView2PermissionKind.Geolocation)]
    [InlineData(CoreWebView2PermissionKind.ClipboardRead)]
    [InlineData(CoreWebView2PermissionKind.OtherSensors)]
    public void Decide_OtherKind_CorrectOrigin_IsDefault(
        CoreWebView2PermissionKind kind)
    {
        var uri = new Uri($"http://127.0.0.1:{DashboardPort}/");
        var result = WebViewPermissionPolicy.Decide(kind, uri, DashboardPort);
        Assert.Equal(CoreWebView2PermissionState.Default, result);
    }

    [Fact]
    public void Decide_Microphone_ExactDashboardOrigin_DirectLane_IsAllow()
    {
        var uri = new Uri($"http://127.0.0.1:{DashboardPort}/plugins/voice");
        Assert.Equal(
            CoreWebView2PermissionState.Allow,
            WebViewPermissionPolicy.Decide(CoreWebView2PermissionKind.Microphone, uri, DashboardPort));
    }

    [Fact]
    public void Decide_Microphone_StoreLane_IsDenyEvenForTheDashboard()
    {
        var uri = new Uri($"http://127.0.0.1:{DashboardPort}/");
        Assert.Equal(
            CoreWebView2PermissionState.Deny,
            WebViewPermissionPolicy.Decide(
                CoreWebView2PermissionKind.Microphone, uri, DashboardPort, storeLane: true));
    }

    [Theory]
    [InlineData("http://localhost:5599/")]
    [InlineData("http://127.0.0.1:5600/")]
    [InlineData("https://127.0.0.1:5599/")]
    [InlineData("http://127.0.0.1.evil.example:5599/")]
    [InlineData("https://example.com/")]
    public void Decide_Microphone_AnyOtherOrigin_IsDeny(string url)
    {
        Assert.Equal(
            CoreWebView2PermissionState.Deny,
            WebViewPermissionPolicy.Decide(
                CoreWebView2PermissionKind.Microphone, new Uri(url), DashboardPort));
    }

    [Fact]
    public void Decide_Microphone_NullOrigin_IsDeny()
    {
        Assert.Equal(
            CoreWebView2PermissionState.Deny,
            WebViewPermissionPolicy.Decide(CoreWebView2PermissionKind.Microphone, null, DashboardPort));
    }

    [Theory]
    [InlineData("http://127.0.0.1:5599/", false)]
    [InlineData("http://127.0.0.1:5599/", true)]
    [InlineData("http://localhost:5599/", false)]
    [InlineData("https://example.com/", false)]
    public void Decide_Camera_IsAlwaysDeny(string url, bool storeLane)
    {
        Assert.Equal(
            CoreWebView2PermissionState.Deny,
            WebViewPermissionPolicy.Decide(
                CoreWebView2PermissionKind.Camera, new Uri(url), DashboardPort, storeLane));
    }

    [Fact]
    public void Decide_Camera_NullOrigin_IsDeny()
    {
        Assert.Equal(
            CoreWebView2PermissionState.Deny,
            WebViewPermissionPolicy.Decide(CoreWebView2PermissionKind.Camera, null, 0));
    }

    [Theory]
    [InlineData("http://127.0.0.1:5599/", true)]
    [InlineData("http://127.0.0.1:5599/x?y=1", true)]
    [InlineData("http://localhost:5599/", false)]
    [InlineData("http://127.0.0.1:80/", false)]
    public void IsExactDashboardOrigin_MatchesExpected(string url, bool expected)
    {
        Assert.Equal(expected, WebViewPermissionPolicy.IsExactDashboardOrigin(new Uri(url), 5599));
    }

    [Fact]
    public void IsExactDashboardOrigin_Null_IsFalse()
    {
        Assert.False(WebViewPermissionPolicy.IsExactDashboardOrigin(null, 5599));
    }

    [Fact]
    public void Decide_NonNotificationsKind_WrongOrigin_IsDefault()
    {
        var uri = new Uri("http://example.com/");
        var result = WebViewPermissionPolicy.Decide(
            CoreWebView2PermissionKind.Geolocation, uri, DashboardPort);
        Assert.Equal(CoreWebView2PermissionState.Default, result);
    }

    [Theory]
    [InlineData("http://127.0.0.1:5599/", 5599, true)]
    [InlineData("http://localhost:5599/", 5599, true)]
    [InlineData("http://localhost:5599/plugins", 5599, true)]
    [InlineData("http://127.0.0.1:5600/", 5600, true)]
    [InlineData("http://127.0.0.1:5599/", 5600, false)]
    [InlineData("https://127.0.0.1:5599/", 5599, false)]
    [InlineData("http://127.0.0.1:80/", 5599, false)]
    [InlineData("http://example.com/", 5599, false)]
    public void IsLocalDashboardOrigin_MatchesExpected(string url, int port, bool expected)
    {
        Uri.TryCreate(url, UriKind.Absolute, out var uri);
        Assert.Equal(expected, WebViewPermissionPolicy.IsLocalDashboardOrigin(uri, port));
    }

    [Fact]
    public void IsLocalDashboardOrigin_Null_IsFalse()
    {
        Assert.False(WebViewPermissionPolicy.IsLocalDashboardOrigin(null, DashboardPort));
    }
}
