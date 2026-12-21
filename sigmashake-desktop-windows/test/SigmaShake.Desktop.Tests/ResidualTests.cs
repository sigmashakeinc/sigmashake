using System;
using System.Globalization;
using System.IO;
using SigmaShake.Desktop;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class ResidualTests
{

    [Fact]
    public void ResolveVersion_ReturnsNonEmptyTrimmedString()
    {
        var v = AppInfo.ResolveVersion();

        Assert.False(string.IsNullOrWhiteSpace(v));
        Assert.Equal(v.Trim(), v);
        Assert.DoesNotContain("+", v);
    }

    [Fact]
    public void ResolveVersion_MatchesSemverIshShape()
    {
        var v = AppInfo.ResolveVersion();
        Assert.Matches(@"^\d+\.\d+\.\d+(\.\d+)?(-.*)?$", v);
    }

    [Fact]
    public void ResolveVersion_FirstThreeComponents_AreNonNegativeIntegers()
    {
        var core = AppInfo.ResolveVersion().Split('-')[0];
        var parts = core.Split('.');
        Assert.True(parts.Length >= 3, $"expected >=3 dotted parts in '{core}'");
        foreach (var part in new[] { parts[0], parts[1], parts[2] })
        {
            Assert.True(
                int.TryParse(part, NumberStyles.Integer, CultureInfo.InvariantCulture, out var n) && n >= 0,
                $"component '{part}' is not a non-negative integer");
        }
    }

    [Fact]
    public void ResolveVersion_IsDeterministicAcrossCalls()
    {
        Assert.Equal(AppInfo.ResolveVersion(), AppInfo.ResolveVersion());
    }

    [Fact]
    public void ResolveVersion_AgreesWith_CachedVersionProperty()
    {
        Assert.Equal(AppInfo.Version, AppInfo.ResolveVersion());
    }

    [Fact]
    public void WorkspaceHash_InvalidatesCache_OnProjectCwdChange()
    {
        lock (TestEnv.EnvGate)
        {
            var rootA = TestEnv.NewTempDir("res-wh-cwdA");
            var rootB = TestEnv.NewTempDir("res-wh-cwdB");
            try
            {
                Directory.CreateDirectory(Path.Combine(rootA, ".sigmashake"));
                Directory.CreateDirectory(Path.Combine(rootB, ".sigmashake"));

                using var env = new EnvScope("SSG_WORKSPACE_NS", "SSG_PROJECT_CWD");
                env.Set("SSG_WORKSPACE_NS", null);

                env.Set("SSG_PROJECT_CWD", rootA);
                var first = ProcQuery.WorkspaceHash();
                Assert.Equal(ProcQuery.WorkspaceHashOf(rootA), first);

                env.Set("SSG_PROJECT_CWD", rootB);
                var second = ProcQuery.WorkspaceHash();
                Assert.Equal(ProcQuery.WorkspaceHashOf(rootB), second);

                Assert.NotEqual(first, second);
            }
            finally
            {
                TestEnv.TryDeleteDir(rootA);
                TestEnv.TryDeleteDir(rootB);
            }
        }
    }

    [Fact]
    public void WorkspaceHash_SameCwd_ReturnsCachedValue()
    {
        lock (TestEnv.EnvGate)
        {
            var root = TestEnv.NewTempDir("res-wh-cwd-cached");
            try
            {
                Directory.CreateDirectory(Path.Combine(root, ".sigmashake"));
                using var env = new EnvScope("SSG_WORKSPACE_NS", "SSG_PROJECT_CWD");
                env.Set("SSG_WORKSPACE_NS", null);
                env.Set("SSG_PROJECT_CWD", root);

                var a = ProcQuery.WorkspaceHash();
                var b = ProcQuery.WorkspaceHash();
                Assert.Equal(a, b);
                Assert.Equal(ProcQuery.WorkspaceHashOf(root), a);
            }
            finally { TestEnv.TryDeleteDir(root); }
        }
    }

    [Fact]
    public void ReadToken_SameMtime_DifferentHomePath_DoesNotAlias()
    {
        var pinnedMtime = new DateTime(2025, 3, 14, 9, 26, 53, DateTimeKind.Utc);

        lock (TestEnv.EnvGate)
        {
            string firstToken;
            using (var homeA = new TempHomeScope("res-tok-pathA"))
            {
                var pathA = homeA.Path("dashboard.token");
                File.WriteAllText(pathA, "{\"token\":\"home-A-token\"}");
                File.SetLastWriteTimeUtc(pathA, pinnedMtime);
                firstToken = TokenReader.ReadToken();
                Assert.Equal("home-A-token", firstToken);
            }

            using (var homeB = new TempHomeScope("res-tok-pathB"))
            {
                var pathB = homeB.Path("dashboard.token");
                File.WriteAllText(pathB, "{\"token\":\"home-B-token\"}");
                File.SetLastWriteTimeUtc(pathB, pinnedMtime);

                var secondToken = TokenReader.ReadToken();
                Assert.Equal("home-B-token", secondToken);
                Assert.NotEqual(firstToken, secondToken);
            }
        }
    }

    [Fact]
    public void ReadToken_SameMtime_DifferentHomePath_LegacyForm_DoesNotAlias()
    {
        var pinnedMtime = new DateTime(2025, 3, 14, 9, 26, 53, DateTimeKind.Utc);

        lock (TestEnv.EnvGate)
        {
            string firstToken;
            using (var homeA = new TempHomeScope("res-tok-legacyA"))
            {
                var pathA = homeA.Path("dashboard.token");
                File.WriteAllText(pathA, "raw-legacy-A");
                File.SetLastWriteTimeUtc(pathA, pinnedMtime);
                firstToken = TokenReader.ReadToken();
                Assert.Equal("raw-legacy-A", firstToken);
            }

            using (var homeB = new TempHomeScope("res-tok-legacyB"))
            {
                var pathB = homeB.Path("dashboard.token");
                File.WriteAllText(pathB, "raw-legacy-B");
                File.SetLastWriteTimeUtc(pathB, pinnedMtime);

                var secondToken = TokenReader.ReadToken();
                Assert.Equal("raw-legacy-B", secondToken);
                Assert.NotEqual(firstToken, secondToken);
            }
        }
    }
}
