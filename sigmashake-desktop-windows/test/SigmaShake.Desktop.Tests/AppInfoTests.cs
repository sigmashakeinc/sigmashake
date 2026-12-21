using System;
using System.Linq;
using System.Text.RegularExpressions;
using SigmaShake.Desktop;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class AppInfoTests
{

    [Fact]
    public void BundleId_MatchesElectrobunBuildId()
    {
        Assert.Equal("com.sigmashake.desktop", AppInfo.BundleId);
    }

    [Fact]
    public void Channel_IsStable()
    {
        Assert.Equal("stable", AppInfo.Channel);
    }

    [Fact]
    public void Arch_IsX64()
    {
        Assert.Equal("x64", AppInfo.Arch);
    }

    [Theory]
    [InlineData("com.sigmashake.desktop")]
    public void BundleId_IsLowercaseReverseDns(string expected)
    {
        Assert.Equal(expected, AppInfo.BundleId);

        Assert.Contains('.', AppInfo.BundleId);
        Assert.Equal(AppInfo.BundleId.ToLowerInvariant(), AppInfo.BundleId);
        Assert.True(AppInfo.BundleId.Split('.').Length >= 3);
        Assert.All(
            AppInfo.BundleId.Split('.'),
            label => Assert.False(string.IsNullOrWhiteSpace(label)));
    }

    [Fact]
    public void Channel_IsNonEmpty()
    {
        Assert.False(string.IsNullOrWhiteSpace(AppInfo.Channel));
    }

    [Fact]
    public void Arch_IsNonEmpty()
    {
        Assert.False(string.IsNullOrWhiteSpace(AppInfo.Arch));
    }

    [Fact]
    public void Version_IsNonNullNonEmpty()
    {
        Assert.NotNull(AppInfo.Version);
        Assert.False(string.IsNullOrWhiteSpace(AppInfo.Version));
    }

    [Fact]
    public void Version_HasNoSourceRevisionSuffix()
    {
        Assert.DoesNotContain("+", AppInfo.Version);
    }

    [Fact]
    public void Version_IsTrimmed()
    {
        Assert.Equal(AppInfo.Version.Trim(), AppInfo.Version);
    }

    [Fact]
    public void Version_MatchesSemverIshShape()
    {
        Assert.Matches(@"^\d+\.\d+\.\d+(\.\d+)?([-.+].*)?$", AppInfo.Version);
    }

    [Fact]
    public void Version_FirstThreeComponents_ParseAsNonNegativeIntegers()
    {
        var coreSegment = AppInfo.Version.Split('-', '+')[0];
        var parts = coreSegment.Split('.');
        Assert.True(parts.Length >= 3, $"expected >=3 dotted parts in '{AppInfo.Version}'");

        foreach (var part in parts.Take(3))
        {
            Assert.True(
                int.TryParse(part, out var n) && n >= 0,
                $"component '{part}' of '{AppInfo.Version}' is not a non-negative integer");
        }
    }

    [Fact]
    public void Version_IsStableAcrossReads()
    {
        var a = AppInfo.Version;
        var b = AppInfo.Version;
        Assert.Same(a, b);
        Assert.Equal(a, b);
    }

    [Fact]
    public void Version_ContainsNoWhitespace()
    {
        Assert.DoesNotContain(AppInfo.Version, c => char.IsWhiteSpace(c));
    }

    [Fact]
    public void AllStaticIdentity_AreAscii()
    {
        foreach (var s in new[] { AppInfo.BundleId, AppInfo.Channel, AppInfo.Arch, AppInfo.Version })
        {
            foreach (var ch in s)
            {
                Assert.True(ch <= 0x7F, $"non-ASCII char U+{(int)ch:X4} in identity value \"{s}\"");
            }
        }
    }

    [Fact]
    public void DocsUrl_IsTheRepository_NotADocsHost()
    {
        Assert.Equal("https://github.com/sigmashakeinc/sigmashake", AppInfo.DocsUrl);
        Assert.DoesNotContain("sigmashake.com", AppInfo.DocsUrl, StringComparison.Ordinal);
    }

    [Fact]
    public void DesktopApp_DocsAction_OpensAppInfoDocsUrl()
    {
        var dir = AppContext.BaseDirectory;
        string? src = null;
        for (int i = 0; i < 12 && dir is not null; i++)
        {
            var candidate = System.IO.Path.Combine(dir, "src", "SigmaShake.Desktop", "DesktopApp.cs");
            if (System.IO.File.Exists(candidate))
            {
                src = candidate;
                break;
            }
            dir = System.IO.Path.GetDirectoryName(dir);
        }
        Assert.NotNull(src);
        var text = System.IO.File.ReadAllText(src!);

        Assert.Contains("OpenExternal(AppInfo.DocsUrl)", text, StringComparison.Ordinal);
        Assert.DoesNotContain("docs.sigmashake.com", text, StringComparison.Ordinal);
    }
}
