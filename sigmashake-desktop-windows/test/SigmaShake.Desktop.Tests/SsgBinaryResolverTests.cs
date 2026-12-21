using System;
using System.Collections.Generic;
using System.IO;
using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class SsgBinaryResolverTests
{
    private static SsgBinaryResolver.Candidate Override(string path) => new(SsgBinaryResolver.KindOverride, path);
    private static SsgBinaryResolver.Candidate Standalone(string path) => new(SsgBinaryResolver.KindStandalone, path);
    private static SsgBinaryResolver.Candidate Bundled(string path) => new(SsgBinaryResolver.KindBundled, path);

    [Fact]
    public void SelectHighestVersion_StandaloneBeatsOverride_WhenOverrideIsDevPlaceholder()
    {
        var candidates = new[]
        {
            Override("C:\\parity\\ssg.exe"),
            Standalone("C:\\Programs\\ssg\\ssg.exe"),
        };
        Dictionary<string, string?> versions = new()
        {
            ["C:\\parity\\ssg.exe"] = "0.0.0-dev",
            ["C:\\Programs\\ssg\\ssg.exe"] = "1.1.8",
        };

        var chosen = SsgBinaryResolver.SelectHighestVersion(candidates, c => versions[c.Path]);

        Assert.NotNull(chosen);
        Assert.Equal(SsgBinaryResolver.KindStandalone, chosen!.Value.Kind);
    }

    [Fact]
    public void SelectHighestVersion_OverrideBeatsStandalone_WhenOverrideIsStrictlyNewer()
    {
        var candidates = new[]
        {
            Override("C:\\parity\\ssg.exe"),
            Standalone("C:\\Programs\\ssg\\ssg.exe"),
        };
        Dictionary<string, string?> versions = new()
        {
            ["C:\\parity\\ssg.exe"] = "1.2.0",
            ["C:\\Programs\\ssg\\ssg.exe"] = "1.1.8",
        };

        var chosen = SsgBinaryResolver.SelectHighestVersion(candidates, c => versions[c.Path]);

        Assert.NotNull(chosen);
        Assert.Equal(SsgBinaryResolver.KindOverride, chosen!.Value.Kind);
    }

    [Fact]
    public void SelectHighestVersion_OverrideWinsTie_AgainstEqualVersionNonOverride()
    {
        var candidates = new[]
        {
            Bundled("C:\\bundled\\ssg.exe"),
            Override("C:\\parity\\ssg.exe"),
        };
        Dictionary<string, string?> versions = new()
        {
            ["C:\\bundled\\ssg.exe"] = "1.1.8",
            ["C:\\parity\\ssg.exe"] = "1.1.8",
        };

        var chosen = SsgBinaryResolver.SelectHighestVersion(candidates, c => versions[c.Path]);

        Assert.NotNull(chosen);
        Assert.Equal(SsgBinaryResolver.KindOverride, chosen!.Value.Kind);
    }

    [Fact]
    public void SelectHighestVersion_OverrideTieBreak_IsOrderIndependent()
    {
        var candidates = new[]
        {
            Override("C:\\parity\\ssg.exe"),
            Bundled("C:\\bundled\\ssg.exe"),
        };
        Dictionary<string, string?> versions = new()
        {
            ["C:\\parity\\ssg.exe"] = "1.1.8",
            ["C:\\bundled\\ssg.exe"] = "1.1.8",
        };

        var chosen = SsgBinaryResolver.SelectHighestVersion(candidates, c => versions[c.Path]);

        Assert.NotNull(chosen);
        Assert.Equal(SsgBinaryResolver.KindOverride, chosen!.Value.Kind);
    }

    [Fact]
    public void SelectHighestVersion_OnlyBundled_FallsBackToBundled()
    {
        var candidates = new[] { Bundled("C:\\bundled\\ssg.exe") };
        Dictionary<string, string?> versions = new() { ["C:\\bundled\\ssg.exe"] = "1.1.8" };

        var chosen = SsgBinaryResolver.SelectHighestVersion(candidates, c => versions[c.Path]);

        Assert.NotNull(chosen);
        Assert.Equal(SsgBinaryResolver.KindBundled, chosen!.Value.Kind);
        Assert.Equal("C:\\bundled\\ssg.exe", chosen.Value.Path);
    }

    [Fact]
    public void SelectHighestVersion_EmptyCandidateList_ReturnsNull()
    {
        Assert.Null(SsgBinaryResolver.SelectHighestVersion(
            Array.Empty<SsgBinaryResolver.Candidate>(), _ => "1.1.8"));
    }

    [Fact]
    public void SelectHighestVersion_UnknownVersionCandidate_LosesToAKnownOne()
    {
        var candidates = new[]
        {
            Standalone("C:\\Programs\\ssg\\ssg.exe"),
            Bundled("C:\\bundled\\ssg.exe"),
        };
        Dictionary<string, string?> versions = new()
        {
            ["C:\\Programs\\ssg\\ssg.exe"] = null,
            ["C:\\bundled\\ssg.exe"] = "1.1.8",
        };

        var chosen = SsgBinaryResolver.SelectHighestVersion(candidates, c => versions[c.Path]);

        Assert.NotNull(chosen);
        Assert.Equal(SsgBinaryResolver.KindBundled, chosen!.Value.Kind);
    }

    [Fact]
    public void StandaloneInstallPath_UsesLocalAppDataEnvVar()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope("LOCALAPPDATA");
            env.Set("LOCALAPPDATA", "C:\\Users\\test\\AppData\\Local");

            var path = SsgBinaryResolver.StandaloneInstallPath();

            Assert.Equal(
                Path.Combine("C:\\Users\\test\\AppData\\Local", "Programs", "ssg", "ssg.exe"),
                path);
        }
    }

    [Fact]
    public void DiscoverCandidates_IncludesStandalone_WhenItExistsOnDisk()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("resolver-standalone");
            using var env = new EnvScope("LOCALAPPDATA", "SSG_BIN", "PATH");
            env.Set("SSG_BIN", null);
            env.Set("PATH", home.HomeDir);

            var localAppData = Path.Combine(home.HomeDir, "AppData", "Local");
            var standaloneDir = Path.Combine(localAppData, "Programs", "ssg");
            Directory.CreateDirectory(standaloneDir);
            var standaloneExe = Path.Combine(standaloneDir, SsgPath.SsgBinName);
            File.WriteAllText(standaloneExe, "stub");
            env.Set("LOCALAPPDATA", localAppData);

            var candidates = SsgBinaryResolver.DiscoverCandidates();

            Assert.Contains(candidates, c => c.Kind == SsgBinaryResolver.KindStandalone && c.Path == standaloneExe);
        }
    }

    [Fact]
    public void DiscoverCandidates_OmitsStandalone_WhenItDoesNotExist()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("resolver-no-standalone");
            using var env = new EnvScope("LOCALAPPDATA", "SSG_BIN", "PATH");
            env.Set("SSG_BIN", null);
            env.Set("PATH", home.HomeDir);
            env.Set("LOCALAPPDATA", Path.Combine(home.HomeDir, "AppData", "Local"));

            var candidates = SsgBinaryResolver.DiscoverCandidates();

            Assert.DoesNotContain(candidates, c => c.Kind == SsgBinaryResolver.KindStandalone);
        }
    }

    [Fact]
    public void DiscoverCandidates_IncludesOverride_OnlyWhenFileExists()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("resolver-override");
            using var env = new EnvScope("LOCALAPPDATA", "SSG_BIN", "PATH");
            env.Set("LOCALAPPDATA", Path.Combine(home.HomeDir, "AppData", "Local"));
            env.Set("PATH", home.HomeDir);

            var missing = Path.Combine(home.HomeDir, "does-not-exist.exe");
            env.Set("SSG_BIN", missing);
            Assert.DoesNotContain(SsgBinaryResolver.DiscoverCandidates(), c => c.Kind == SsgBinaryResolver.KindOverride);

            var real = Path.Combine(home.HomeDir, "override-ssg.exe");
            File.WriteAllText(real, "stub");
            env.Set("SSG_BIN", real);
            Assert.Contains(SsgBinaryResolver.DiscoverCandidates(), c => c.Kind == SsgBinaryResolver.KindOverride && c.Path == real);
        }
    }

    [Fact]
    public void CachedVersion_DoesNotReProbe_WhenMtimeUnchanged()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("resolver-cache");
            SsgBinaryResolver.ClearVersionCacheForTests();

            var path = Path.Combine(home.HomeDir, "ssg.exe");
            File.WriteAllText(path, "stub");

            int probeCalls = 0;
            string? Probe(string p)
            {
                probeCalls++;
                return "1.1.8";
            }

            var v1 = SsgBinaryResolver.CachedVersion(path, Probe);
            var v2 = SsgBinaryResolver.CachedVersion(path, Probe);

            Assert.Equal("1.1.8", v1);
            Assert.Equal("1.1.8", v2);
            Assert.Equal(1, probeCalls);
        }
    }

    [Fact]
    public void CachedVersion_ReProbes_AfterMtimeChanges()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("resolver-cache-mtime");
            SsgBinaryResolver.ClearVersionCacheForTests();

            var path = Path.Combine(home.HomeDir, "ssg.exe");
            File.WriteAllText(path, "stub-v1");

            int probeCalls = 0;
            string? Probe(string p)
            {
                probeCalls++;
                return probeCalls == 1 ? "1.1.6" : "1.1.8";
            }

            var v1 = SsgBinaryResolver.CachedVersion(path, Probe);

            File.WriteAllText(path, "stub-v2");
            File.SetLastWriteTimeUtc(path, DateTime.UtcNow.AddSeconds(5));

            var v2 = SsgBinaryResolver.CachedVersion(path, Probe);

            Assert.Equal("1.1.6", v1);
            Assert.Equal("1.1.8", v2);
            Assert.Equal(2, probeCalls);
        }
    }

    [Fact]
    public void CachedVersion_MissingFile_AlwaysReProbes_NeverCachesAMiss()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("resolver-cache-missing");
            SsgBinaryResolver.ClearVersionCacheForTests();

            var path = Path.Combine(home.HomeDir, "does-not-exist.exe");
            int probeCalls = 0;
            string? Probe(string p) { probeCalls++; return null; }

            SsgBinaryResolver.CachedVersion(path, Probe);
            SsgBinaryResolver.CachedVersion(path, Probe);

            Assert.Equal(2, probeCalls);
        }
    }
}
