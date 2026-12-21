using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Ui;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class WebView2SecurityTests
{

    [Theory]
    [InlineData("https://app.sigmashake.local/views/setup/index.html")]
    [InlineData("https://app.sigmashake.local/views/wizard/index.html")]
    [InlineData("https://app.sigmashake.local/")]
    [InlineData("HTTPS://APP.SIGMASHAKE.LOCAL/views/setup/index.html")]
    public void IsAllowedMessageOrigin_AllowsVirtualHost(string source)
    {
        Assert.True(ViewBridge.IsAllowedMessageOrigin(source));
    }

    [Theory]
    [InlineData("http://app.sigmashake.local/views/setup/index.html")]
    [InlineData("http://127.0.0.1:5599/")]
    [InlineData("http://127.0.0.1:5599/plugins/workspace/")]
    [InlineData("http://localhost:5599/")]
    [InlineData("https://github.com/sigmashakeinc/sigmashake")]
    [InlineData("https://sigmashake.com/about")]
    [InlineData("https://evil.example.com/attack")]
    [InlineData("https://app.sigmashake.local.evil.example/")]
    [InlineData("https://notapp.sigmashake.local/")]
    [InlineData("file:///C:/Windows/System32/cmd.exe")]
    [InlineData("javascript:alert(1)")]
    [InlineData("ms-settings:network")]
    [InlineData("")]
    [InlineData("not a url")]
    [InlineData("/relative/path")]
    public void IsAllowedMessageOrigin_RejectsNonVirtualHostOrigins(string source)
    {
        Assert.False(ViewBridge.IsAllowedMessageOrigin(source));
    }

    [Fact]
    public void IsAllowedMessageOrigin_RejectsNull()
    {
        Assert.False(ViewBridge.IsAllowedMessageOrigin(null));
    }

    [Fact]
    public void IsAllowedMessageOrigin_IsStricterThanIsInternal_For127()
    {
        const string dashboardUrl = "http://127.0.0.1:5599/";
        Assert.True(UrlPolicy.IsInternal(dashboardUrl));
        Assert.False(ViewBridge.IsAllowedMessageOrigin(dashboardUrl));
    }

    [Theory]
    [InlineData("http://127.0.0.1:5599/")]
    [InlineData("http://127.0.0.1:5599/plugins/workspace/?openFile=x")]
    [InlineData("http://localhost:5599/audit")]
    [InlineData("https://app.sigmashake.local/views/setup/index.html")]
    [InlineData("https://app.sigmashake.local/views/wizard/index.html")]
    public void NavigationDecision_AllowsInternalHosts(string url)
    {
        Assert.True(UrlPolicy.IsInternal(url));
        Assert.False(UrlPolicy.ShouldOpenExternally(url));
    }

    [Theory]
    [InlineData("https://github.com/sigmashakeinc/sigmashake")]
    [InlineData("https://sigmashake.com/about")]
    [InlineData("http://example.com/")]
    [InlineData("https://evil.example.com/attack")]
    public void NavigationDecision_ExternalHttps_CancelsAndRoutesToBrowser(string url)
    {
        Assert.False(UrlPolicy.IsInternal(url));
        Assert.True(UrlPolicy.ShouldOpenExternally(url));
    }

    [Theory]
    [InlineData("file:///C:/Windows/System32/cmd.exe")]
    [InlineData("ms-settings:network")]
    [InlineData("javascript:alert(1)")]
    public void NavigationDecision_NonHttpForeignScheme_CancelsOnly(string url)
    {
        Assert.False(UrlPolicy.IsInternal(url));
        Assert.False(UrlPolicy.ShouldOpenExternally(url));
    }

    [Theory]
    [InlineData("http://127.0.0.1:5599/")]
    [InlineData("https://github.com/sigmashakeinc/sigmashake")]
    [InlineData("file:///C:/tmp/x")]
    [InlineData("javascript:alert(1)")]
    public void NavigationDecision_BranchesAreMutuallyExclusive(string url)
    {
        var isInternal = UrlPolicy.IsInternal(url);
        var shouldExternal = UrlPolicy.ShouldOpenExternally(url);

        Assert.False(isInternal && shouldExternal);
    }

    [Theory]
    [InlineData("https://localhost.evil.example/")]
    [InlineData("https://127.0.0.1.evil.example/")]
    [InlineData("https://app.sigmashake.local.evil.example/")]
    public void NavigationDecision_SuffixSpoofs_AreExternal_NotInternal(string url)
    {
        Assert.False(UrlPolicy.IsInternal(url));
        Assert.True(UrlPolicy.ShouldOpenExternally(url));
    }
}
