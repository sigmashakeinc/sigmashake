using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class UrlPolicyTests
{

    [Theory]
    [InlineData("http://127.0.0.1:5599/")]
    [InlineData("http://127.0.0.1:5599/plugins/workspace/?openFile=x")]
    [InlineData("http://localhost:5599/")]
    [InlineData("https://app.sigmashake.local/views/setup/index.html")]
    [InlineData("HTTPS://APP.SIGMASHAKE.LOCAL/views/wizard/index.html")]
    public void IsInternal_TrueForAppOwnedHosts(string url)
    {
        Assert.True(UrlPolicy.IsInternal(url));
    }

    [Theory]
    [InlineData("https://github.com/sigmashakeinc/sigmashake")]
    [InlineData("https://sigmashake.com/about")]
    [InlineData("https://docs.sigmashake.com/")]
    [InlineData("https://localhost.evil.example/")]
    [InlineData("https://127.0.0.1.evil.example/")]
    public void IsInternal_FalseForExternalHosts(string url)
    {
        Assert.False(UrlPolicy.IsInternal(url));
    }

    [Theory]
    [InlineData(null)]
    [InlineData("")]
    [InlineData("not a url")]
    [InlineData("/relative/path")]
    public void IsInternal_FalseForUnparseableOrRelative(string? url)
    {
        Assert.False(UrlPolicy.IsInternal(url));
    }

    [Theory]
    [InlineData("https://github.com/sigmashakeinc/sigmashake")]
    [InlineData("https://sigmashake.com/about")]
    [InlineData("http://example.com/")]
    public void ShouldOpenExternally_TrueForExternalHttpTargets(string url)
    {
        Assert.True(UrlPolicy.ShouldOpenExternally(url));
    }

    [Theory]
    [InlineData("http://127.0.0.1:5599/")]
    [InlineData("http://localhost:5599/audit")]
    [InlineData("https://app.sigmashake.local/views/setup/index.html")]
    public void ShouldOpenExternally_FalseForInternalHosts(string url)
    {
        Assert.False(UrlPolicy.ShouldOpenExternally(url));
    }

    [Theory]
    [InlineData("file:///C:/Windows/System32/cmd.exe")]
    [InlineData("ms-settings:network")]
    [InlineData("javascript:alert(1)")]
    [InlineData(null)]
    [InlineData("")]
    [InlineData("not a url")]
    public void ShouldOpenExternally_FalseForNonHttpOrUnparseable(string? url)
    {
        Assert.False(UrlPolicy.ShouldOpenExternally(url));
    }

    [Theory]
    [InlineData("http://127.0.0.1:5599/")]
    [InlineData("https://github.com/sigmashakeinc/sigmashake")]
    [InlineData("file:///C:/tmp/x")]
    public void InternalAndExternal_AreMutuallyExclusive(string url)
    {
        Assert.False(UrlPolicy.IsInternal(url) && UrlPolicy.ShouldOpenExternally(url));
    }
}
