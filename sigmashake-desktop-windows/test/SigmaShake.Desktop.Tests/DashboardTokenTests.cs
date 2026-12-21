using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class DashboardTokenTests
{
    private const string Url = "http://127.0.0.1:5599/";

    [Fact]
    public void WithDashboardToken_EmptyToken_ReturnsUrlUnchanged()
    {
        Assert.Equal(Url, DashboardToken.WithDashboardToken(Url, token: ""));
    }

    [Fact]
    public void WithDashboardToken_NoQuery_AppendsWithQuestionMark()
    {
        var result = DashboardToken.WithDashboardToken(Url, token: "abc");
        Assert.Equal("http://127.0.0.1:5599/?token=abc", result);
    }

    [Fact]
    public void WithDashboardToken_ExistingQuery_AppendsWithAmpersand()
    {
        var result = DashboardToken.WithDashboardToken(
            "http://127.0.0.1:5599/plugins/workspace/?openFile=x",
            token: "abc");
        Assert.Equal("http://127.0.0.1:5599/plugins/workspace/?openFile=x&token=abc", result);
    }

    [Fact]
    public void WithDashboardToken_AlreadyHasToken_IsIdempotent()
    {
        var alreadyAuthed = "http://127.0.0.1:5599/?token=existing";
        Assert.Equal(alreadyAuthed, DashboardToken.WithDashboardToken(alreadyAuthed, token: "new"));
    }

    [Fact]
    public void WithDashboardToken_TokenAsTrailingParam_IsAlsoIdempotent()
    {
        var url = "http://127.0.0.1:5599/?a=1&token=existing";
        Assert.Equal(url, DashboardToken.WithDashboardToken(url, token: "new"));
    }

    [Fact]
    public void WithDashboardToken_UrlEncodesTheToken()
    {
        var result = DashboardToken.WithDashboardToken(Url, token: "a b/c&d");
        Assert.Equal("http://127.0.0.1:5599/?token=a%20b%2Fc%26d", result);
    }
}
