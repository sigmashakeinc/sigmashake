using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class WebView2RuntimeTests
{
    private sealed class WebView2RuntimeNotFoundException : Exception
    {
        public WebView2RuntimeNotFoundException()
            : base("Couldn't find a compatible Webview2 Runtime installation to host WebViews.")
        {
        }
    }

    [Fact]
    public void IsRuntimeMissing_Null_IsFalse()
    {
        Assert.False(WebView2Runtime.IsRuntimeMissing(null));
    }

    [Fact]
    public void IsRuntimeMissing_MatchesTheRuntimeNotFoundTypeName()
    {
        Assert.True(WebView2Runtime.IsRuntimeMissing(new WebView2RuntimeNotFoundException()));
    }

    [Fact]
    public void IsRuntimeMissing_WalksInnerExceptionChain()
    {
        var wrapped = new InvalidOperationException(
            "setup window load failed",
            new WebView2RuntimeNotFoundException());
        Assert.True(WebView2Runtime.IsRuntimeMissing(wrapped));
    }

    [Fact]
    public void IsRuntimeMissing_WalksAggregateExceptionBranches()
    {
        var agg = new AggregateException(
            new InvalidOperationException("unrelated"),
            new InvalidOperationException("outer", new WebView2RuntimeNotFoundException()));
        Assert.True(WebView2Runtime.IsRuntimeMissing(agg));
    }

    [Fact]
    public void IsRuntimeMissing_MatchesMissingWebView2Assembly()
    {
        var fnf = new FileNotFoundException(
            "Could not load file or assembly 'Microsoft.Web.WebView2.Core, Version=1.0.0.0'.");
        Assert.True(WebView2Runtime.IsRuntimeMissing(fnf));

        var byFileName = new FileNotFoundException("Could not load assembly.", "Microsoft.Web.WebView2.Core");
        Assert.True(WebView2Runtime.IsRuntimeMissing(byFileName));
    }

    [Fact]
    public void IsRuntimeMissing_MatchesMissingWebView2LoaderDll()
    {
        var dll = new DllNotFoundException("Unable to load DLL 'WebView2Loader.dll' or one of its dependencies.");
        Assert.True(WebView2Runtime.IsRuntimeMissing(dll));
    }

    [Fact]
    public void IsRuntimeMissing_FalseForUnrelatedFailures()
    {
        Assert.False(WebView2Runtime.IsRuntimeMissing(new InvalidOperationException("boom")));
        Assert.False(WebView2Runtime.IsRuntimeMissing(new FileNotFoundException("missing config.json")));
        Assert.False(WebView2Runtime.IsRuntimeMissing(new DllNotFoundException("some-other-native.dll")));
        Assert.False(WebView2Runtime.IsRuntimeMissing(
            new AggregateException(new TimeoutException("port probe timed out"))));
    }

    [Fact]
    public void IsRuntimeMissing_DeepUnrelatedChain_IsFalse()
    {
        Assert.False(WebView2Runtime.IsRuntimeMissing(
            new InvalidOperationException(
                "outer",
                new InvalidOperationException("mid", new InvalidOperationException("inner")))));
    }

    [Fact]
    public void MissingRuntimeMessage_IsAsciiOnly_AndCarriesTheBootstrapperUrl()
    {
        foreach (var ch in WebView2Runtime.MissingRuntimeMessage)
        {
            Assert.True(
                ch <= 0x7F,
                $"non-ASCII char U+{(int)ch:X4} ('{ch}') in MissingRuntimeMessage");
        }

        Assert.Contains(WebView2Runtime.BootstrapperUrl, WebView2Runtime.MissingRuntimeMessage);

        Assert.StartsWith("https://go.microsoft.com/fwlink/", WebView2Runtime.BootstrapperUrl);
    }
}
