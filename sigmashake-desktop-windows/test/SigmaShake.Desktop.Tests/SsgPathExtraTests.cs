using System;
using System.IO;
using System.Threading.Tasks;
using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class SsgPathExtraTests
{

    [Fact]
    public void ResolveSsgBinary_FindsSsgOnPath_ViaWhere()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ssg-path-hit");
            using var env = new EnvScope("SSG_BIN", "PATH");
            env.Set("SSG_BIN", null);

            var pathDir = Path.Combine(home.HomeDir, "onpath");
            Directory.CreateDirectory(pathDir);
            var ssgOnPath = Path.Combine(pathDir, SsgPath.SsgBinName);
            File.WriteAllText(ssgOnPath, "stub");
            env.Set("PATH", pathDir);

            var resolved = SsgPath.ResolveSsgBinary();

            Assert.NotNull(resolved);
            Assert.True(File.Exists(resolved));
            Assert.Equal(
                Path.GetFullPath(ssgOnPath),
                Path.GetFullPath(resolved!),
                ignoreCase: true);
        }
    }

    [Fact]
    public void ResolveSsgBinary_UserCacheWins_OverPathHit()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ssg-cache-over-path");
            using var env = new EnvScope("SSG_BIN", "PATH");
            env.Set("SSG_BIN", null);

            var pathDir = Path.Combine(home.HomeDir, "onpath");
            Directory.CreateDirectory(pathDir);
            File.WriteAllText(Path.Combine(pathDir, SsgPath.SsgBinName), "stub-path");
            env.Set("PATH", pathDir);

            var binDir = Path.Combine(home.HomeDir, "bin");
            Directory.CreateDirectory(binDir);
            var cached = Path.Combine(binDir, SsgPath.SsgBinName);
            File.WriteAllText(cached, "stub-cache");

            Assert.Equal(cached, SsgPath.ResolveSsgBinary());
        }
    }

    [Fact]
    public void ResolveSsgBinary_WhereMisses_WhenPathHasNoSsg()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ssg-where-miss");
            using var env = new EnvScope("SSG_BIN", "PATH");
            env.Set("SSG_BIN", null);

            var emptyDir = Path.Combine(home.HomeDir, "empty");
            Directory.CreateDirectory(emptyDir);
            env.Set("PATH", emptyDir);

            Assert.Null(SsgPath.ResolveSsgBinary());
        }
    }

    [Fact]
    public void BundledSsgVersion_MissingExe_ReturnsNull()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ssg-ver-missing");

            var bogus = Path.Combine(home.HomeDir, "no-such-ssg.exe");
            Assert.False(File.Exists(bogus));

            Assert.Null(SsgPath.BundledSsgVersion(bogus));
        }
    }

    [Fact]
    public void BundledSsgVersion_EmptyPath_ReturnsNull()
    {
        Assert.Null(SsgPath.BundledSsgVersion(string.Empty));
    }

    [Fact]
    public void BundledSsgVersion_WhitespacePath_ReturnsNull()
    {
        Assert.Null(SsgPath.BundledSsgVersion("   "));
    }

    [Fact]
    public async Task BundledSsgVersion_RealExe_DoesNotThrow()
    {
        string cmd = RealCmdExePath();
        var probe = Task.Run(() => SsgPath.BundledSsgVersion(cmd));
        await probe.WaitAsync(TimeSpan.FromSeconds(30));
        Assert.Null(probe.Exception);
    }

    [Fact]
    public void BundledSsgVersion_DoesNotThrow_OnDirectoryPath()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ssg-ver-dir");

            Assert.True(Directory.Exists(home.HomeDir));
            Assert.Null(SsgPath.BundledSsgVersion(home.HomeDir));
        }
    }

    private static string RealCmdExePath()
    {
        string? comspec = Environment.GetEnvironmentVariable("ComSpec");
        if (!string.IsNullOrEmpty(comspec) && File.Exists(comspec))
        {
            return comspec;
        }

        string sys = Environment.GetFolderPath(Environment.SpecialFolder.System);
        string candidate = Path.Combine(sys, "cmd.exe");
        return File.Exists(candidate) ? candidate : "cmd.exe";
    }
}
