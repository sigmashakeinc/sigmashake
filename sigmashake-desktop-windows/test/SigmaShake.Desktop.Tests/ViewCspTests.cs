using System.IO;
using System.Text.RegularExpressions;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class ViewCspTests
{
    private const string ExpectedCsp =
        "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
        "font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; object-src 'none'";

    private static readonly Regex CspMeta = new(
        "<meta\\s+http-equiv=\"Content-Security-Policy\"\\s+content=\"([^\"]*)\"\\s*/?>",
        RegexOptions.IgnoreCase | RegexOptions.Singleline);

    private static readonly Regex InlineCode = new(
        "<script(\\s[^>]*)?>\\s*[^<\\s]|<style[\\s>]|\\sstyle\\s*=|\\son[a-z]+\\s*=",
        RegexOptions.IgnoreCase | RegexOptions.Singleline);

    public static TheoryData<string> Views => new() { "setup", "wizard" };

    private static string ReadView(string view)
    {
        var path = Path.Combine(AppContext.BaseDirectory, "views", view, "index.html");
        Assert.True(File.Exists(path),
            $"Bundled {view} view not found at {path}. " +
            "Run 'bun run bundle:views' from sigmashake-desktop-windows/ to regenerate.");
        return File.ReadAllText(path);
    }

    [Theory]
    [MemberData(nameof(Views))]
    public void View_CarriesExactlyOneCspMeta_WithTheExpectedPolicy(string view)
    {
        var matches = CspMeta.Matches(ReadView(view));
        Assert.Single(matches);
        Assert.Equal(ExpectedCsp, matches[0].Groups[1].Value);
    }

    [Theory]
    [MemberData(nameof(Views))]
    public void View_CspMeta_PrecedesEveryScriptAndLink(string view)
    {
        var html = ReadView(view);
        var meta = html.IndexOf("Content-Security-Policy", System.StringComparison.OrdinalIgnoreCase);
        Assert.True(meta >= 0);
        var script = html.IndexOf("<script", System.StringComparison.OrdinalIgnoreCase);
        var link = html.IndexOf("<link", System.StringComparison.OrdinalIgnoreCase);
        Assert.True(script < 0 || meta < script);
        Assert.True(link < 0 || meta < link);
    }

    [Theory]
    [MemberData(nameof(Views))]
    public void View_HasNoInlineCode_ThatThePolicyBlocks(string view)
    {
        var match = InlineCode.Match(ReadView(view));
        Assert.False(match.Success, $"{view} view has inline code that the CSP blocks: {match.Value}");
    }

    [Fact]
    public void Policy_AllowsNoRemoteOrigin_AndNoUnsafeKeyword()
    {
        Assert.DoesNotContain("unsafe-inline", ExpectedCsp, System.StringComparison.Ordinal);
        Assert.DoesNotContain("unsafe-eval", ExpectedCsp, System.StringComparison.Ordinal);
        Assert.DoesNotContain("*", ExpectedCsp, System.StringComparison.Ordinal);
        Assert.DoesNotContain("http:", ExpectedCsp, System.StringComparison.Ordinal);
        Assert.DoesNotContain("https:", ExpectedCsp, System.StringComparison.Ordinal);
    }
}
