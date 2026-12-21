#nullable enable
using System;
using System.IO;
using System.Linq;
using SigmaShake.Desktop;
using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class ExtractedHelpersTests
{

    [Fact]
    public void Classify_NullArgs_ReturnsEmpty()
    {
        Assert.Empty(ArgvRouter.Classify(null!));
    }

    [Fact]
    public void Classify_EmptyArray_ReturnsEmpty()
    {
        Assert.Empty(ArgvRouter.Classify(Array.Empty<string>()));
    }

    [Fact]
    public void Classify_BlankAndWhitespaceArgs_AreSkipped()
    {
        var intents = ArgvRouter.Classify(new[] { "", "   ", "\t", "\n" });
        Assert.Empty(intents);
    }

    [Fact]
    public void Classify_SigmashakeDeepLink_RaisesDashboard_NoPath()
    {
        var intents = ArgvRouter.Classify(new[] { "sigmashake://open/dashboard" });

        var only = Assert.Single(intents);
        Assert.Equal(ArgIntentKind.RaiseDashboard, only.Kind);
        Assert.Null(only.Path);
    }

    [Fact]
    public void Classify_SigmashakeDeepLink_IsCaseInsensitive()
    {
        var intents = ArgvRouter.Classify(new[] { "SigmaShake://Raise" });

        var only = Assert.Single(intents);
        Assert.Equal(ArgIntentKind.RaiseDashboard, only.Kind);
    }

    [Fact]
    public void Classify_FileUrlToRulesFile_ResolvesLocalPath_OpenFile()
    {
        var intents = ArgvRouter.Classify(new[] { "file:///C:/proj/my%20rule.rules" });

        var only = Assert.Single(intents);
        Assert.Equal(ArgIntentKind.OpenFile, only.Kind);
        Assert.NotNull(only.Path);
        Assert.EndsWith(".rules", only.Path, StringComparison.OrdinalIgnoreCase);
        Assert.EndsWith("my rule.rules", only.Path);
        Assert.DoesNotContain("file://", only.Path);
    }

    [Fact]
    public void Classify_MalformedFileUrl_IsSkipped_NoThrow()
    {
        var intents = ArgvRouter.Classify(new[] { "file://", "file://bad" });
        Assert.Empty(intents);
    }

    [Fact]
    public void Classify_FileUrlToNonRulesFile_IsSkipped()
    {
        var intents = ArgvRouter.Classify(new[] { "file:///C:/proj/notes.txt" });
        Assert.Empty(intents);
    }

    [Fact]
    public void Classify_BareAbsoluteRulesPath_OpenFile_VerbatimPath()
    {
        var intents = ArgvRouter.Classify(new[] { @"C:\proj\x.rules" });

        var only = Assert.Single(intents);
        Assert.Equal(ArgIntentKind.OpenFile, only.Kind);
        Assert.Equal(@"C:\proj\x.rules", only.Path);
    }

    [Fact]
    public void Classify_RelativeRulesPathWithSeparator_OpenFile()
    {
        var intents = ArgvRouter.Classify(new[] { "sub/x.rules" });

        var only = Assert.Single(intents);
        Assert.Equal(ArgIntentKind.OpenFile, only.Kind);
        Assert.Equal("sub/x.rules", only.Path);
    }

    [Fact]
    public void Classify_BareRulesNameNoSeparator_IsSkipped()
    {
        var intents = ArgvRouter.Classify(new[] { "x.rules" });
        Assert.Empty(intents);
    }

    [Fact]
    public void Classify_NonRulesBarePath_IsSkipped()
    {
        var intents = ArgvRouter.Classify(new[] { @"C:\x.txt" });
        Assert.Empty(intents);
    }

    [Fact]
    public void Classify_LeadingTrailingWhitespace_IsTrimmedBeforeClassifying()
    {
        var intents = ArgvRouter.Classify(new[] { "  sigmashake://x  " });

        var only = Assert.Single(intents);
        Assert.Equal(ArgIntentKind.RaiseDashboard, only.Kind);
    }

    [Fact]
    public void Classify_ActivateDeepLink_YieldsOnlyRaiseDashboard_AndNoLicenseIsRead()
    {
        const string jwt = "fakeHeader.fakePayload.fakeSignature";
        foreach (var uri in new[]
        {
            $"sigmashake://activate?license={Uri.EscapeDataString(jwt)}",
            "sigmashake://Activate?License=a.b.c",
            "sigmashake://activate",
            "sigmashake://activate?license=",
            "sigmashake://activate?foo=bar",
        })
        {
            var intents = ArgvRouter.Classify(new[] { uri });
            var only = Assert.Single(intents);
            Assert.Equal(ArgIntentKind.RaiseDashboard, only.Kind);
            Assert.Null(only.Path);
        }
    }

    [Fact]
    public void ArgIntentKind_HasNoLicenseActivationMember()
    {
        Assert.Equal(new[] { "OpenFile", "RaiseDashboard" }, Enum.GetNames<ArgIntentKind>().OrderBy(n => n).ToArray());
    }

    [Fact]
    public void Classify_MixedArgs_PreserveOrderAndCount()
    {
        var intents = ArgvRouter.Classify(new[]
        {
            "sigmashake://open",
            "",
            @"C:\proj\a.rules",
            "x.rules",
            "file:///C:/b.rules",
            @"C:\readme.txt",
            "file://",
            "sub/c.rules",
        });

        Assert.Equal(4, intents.Count);
        Assert.Equal(ArgIntentKind.RaiseDashboard, intents[0].Kind);
        Assert.Null(intents[0].Path);

        Assert.Equal(ArgIntentKind.OpenFile, intents[1].Kind);
        Assert.Equal(@"C:\proj\a.rules", intents[1].Path);

        Assert.Equal(ArgIntentKind.OpenFile, intents[2].Kind);
        Assert.NotNull(intents[2].Path);
        Assert.EndsWith("b.rules", intents[2].Path);

        Assert.Equal(ArgIntentKind.OpenFile, intents[3].Kind);
        Assert.Equal("sub/c.rules", intents[3].Path);
    }

    [Theory]
    [InlineData(@"C:\proj\x.rules", true)]
    [InlineData("D:relative.rules", true)]
    [InlineData(@"\\srv\share\x.rules", true)]
    [InlineData("sub/x.rules", true)]
    [InlineData(@"sub\x.rules", true)]
    [InlineData("x.rules", false)]
    [InlineData("plainname", false)]
    [InlineData("", false)]
    public void LooksLikePath_Heuristic(string arg, bool expected)
    {
        Assert.Equal(expected, ArgvRouter.LooksLikePath(arg));
    }

    [Fact]
    public void Resolve_CwdEqualsHome_ReturnsHome()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope("HOME", "USERPROFILE");
            var home = TestEnv.NewTempDir("pd-home-eq");
            var savedCwd = Directory.GetCurrentDirectory();
            try
            {
                env.Set("HOME", home);
                env.Set("USERPROFILE", home);
                Directory.SetCurrentDirectory(home);

                var resolved = ProjectDir.Resolve();
                Assert.True(
                    string.Equals(resolved, home, StringComparison.OrdinalIgnoreCase),
                    $"expected home '{home}', got '{resolved}'");
            }
            finally
            {
                Directory.SetCurrentDirectory(savedCwd);
                TestEnv.TryDeleteDir(home);
            }
        }
    }

    [Fact]
    public void Resolve_CwdOutsideHome_ReturnsHome()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope("HOME", "USERPROFILE");
            var home = TestEnv.NewTempDir("pd-home-out");
            var elsewhere = TestEnv.NewTempDir("pd-elsewhere");
            var savedCwd = Directory.GetCurrentDirectory();
            try
            {
                env.Set("HOME", home);
                env.Set("USERPROFILE", home);
                Directory.SetCurrentDirectory(elsewhere);

                Assert.Equal(home, ProjectDir.Resolve());
            }
            finally
            {
                Directory.SetCurrentDirectory(savedCwd);
                TestEnv.TryDeleteDir(home);
                TestEnv.TryDeleteDir(elsewhere);
            }
        }
    }

    [Fact]
    public void Resolve_CwdUnderSystemSubtree_ReturnsHome()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope("HOME", "USERPROFILE");
            var home = TestEnv.NewTempDir("pd-home-sys");
            var sysDir = Path.Combine(home, "AppData", "Local", "SigmaShake");
            Directory.CreateDirectory(sysDir);
            var savedCwd = Directory.GetCurrentDirectory();
            try
            {
                env.Set("HOME", home);
                env.Set("USERPROFILE", home);
                Directory.SetCurrentDirectory(sysDir);

                Assert.Equal(home, ProjectDir.Resolve());
            }
            finally
            {
                Directory.SetCurrentDirectory(savedCwd);
                TestEnv.TryDeleteDir(home);
            }
        }
    }

    [Fact]
    public void Resolve_CwdRealProjectUnderHome_ReturnsCwd()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope("HOME", "USERPROFILE");
            var home = TestEnv.NewTempDir("pd-home-proj");
            var project = Path.Combine(home, "code", "my-project");
            Directory.CreateDirectory(project);
            var savedCwd = Directory.GetCurrentDirectory();
            try
            {
                env.Set("HOME", home);
                env.Set("USERPROFILE", home);
                Directory.SetCurrentDirectory(project);

                Assert.Equal(Directory.GetCurrentDirectory(), ProjectDir.Resolve());
            }
            finally
            {
                Directory.SetCurrentDirectory(savedCwd);
                TestEnv.TryDeleteDir(home);
            }
        }
    }
}
