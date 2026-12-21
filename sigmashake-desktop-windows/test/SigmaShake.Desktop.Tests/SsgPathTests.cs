using System;
using System.IO;
using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class SsgPathTests
{
    [Fact]
    public void ResolveSsgBinary_HonorsSsgBinOverride_WhenFileExists()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ssg-override");
            using var env = new EnvScope("SSG_BIN");

            var custom = Path.Combine(home.HomeDir, "custom-ssg.exe");
            File.WriteAllText(custom, "stub");
            env.Set("SSG_BIN", custom);

            Assert.Equal(custom, SsgPath.ResolveSsgBinary());
        }
    }

    [Fact]
    public void ResolveSsgBinary_IgnoresSsgBinOverride_WhenFileMissing()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ssg-override-missing");
            using var env = new EnvScope("SSG_BIN", "PATH");

            env.Set("SSG_BIN", Path.Combine(home.HomeDir, "does-not-exist.exe"));
            env.Set("PATH", home.HomeDir);

            Assert.Null(SsgPath.ResolveSsgBinary());
        }
    }

    [Fact]
    public void ResolveSsgBinary_FallsBackToUserCache()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ssg-usercache");
            using var env = new EnvScope("SSG_BIN", "PATH");
            env.Set("SSG_BIN", null);
            env.Set("PATH", home.HomeDir);

            var binDir = Path.Combine(home.HomeDir, "bin");
            Directory.CreateDirectory(binDir);
            var cached = Path.Combine(binDir, SsgPath.SsgBinName);
            File.WriteAllText(cached, "stub");

            Assert.Equal(cached, SsgPath.ResolveSsgBinary());
        }
    }

    [Fact]
    public void ResolveSsgBinary_ReturnsNull_WhenNowhereResolvable()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ssg-none");
            using var env = new EnvScope("SSG_BIN", "PATH");
            env.Set("SSG_BIN", null);
            env.Set("PATH", home.HomeDir);

            Assert.Null(SsgPath.ResolveSsgBinary());
        }
    }

    [Fact]
    public void SsgBinName_IsTheWindowsBinary()
    {
        Assert.Equal("ssg.exe", SsgPath.SsgBinName);
    }

    [Fact]
    public void SsgHookwBinName_IsTheWindowlessBinary()
    {
        Assert.Equal("ssg-hookw.exe", SsgPath.SsgHookwBinName);
    }

    [Fact]
    public void WarnIfConsoleSubsystem_OnConsolePe_ReturnsConsole_AndLogs()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("warn-console");

            var path = Path.Combine(home.HomeDir, "console-ssg.exe");
            File.WriteAllBytes(path, TestEnv.BuildPe(0x10b, 3));

            Assert.Equal(PeSubsystemKind.Console, SsgPath.WarnIfConsoleSubsystem(path));

            var log = TestEnv.ReadAllTextShared(Logging.LogFilePathForToday());
            Assert.Contains("console-subsystem", log);
            Assert.Contains("ssg-hookw", log);
        }
    }

    [Fact]
    public void WarnIfConsoleSubsystem_OnGuiPe_ReturnsGui_NoWarning()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("warn-gui");

            var path = Path.Combine(home.HomeDir, "gui-ssg.exe");
            File.WriteAllBytes(path, TestEnv.BuildPe(0x10b, 2));

            Assert.Equal(PeSubsystemKind.Gui, SsgPath.WarnIfConsoleSubsystem(path));

            var log = TestEnv.ReadAllTextShared(Logging.LogFilePathForToday());
            Assert.Contains("ssg subsystem check: Gui", log);
            Assert.DoesNotContain("WARNING", log);
        }
    }

    [Fact]
    public void WarnIfConsoleSubsystem_OnMissingFile_ReturnsUnknown_DoesNotThrow()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("warn-missing");

            var path = Path.Combine(home.HomeDir, "does-not-exist.exe");
            var ex = Record.Exception(() =>
                Assert.Equal(PeSubsystemKind.Unknown, SsgPath.WarnIfConsoleSubsystem(path)));
            Assert.Null(ex);
        }
    }

    [Fact]
    public void SsgEnv_OverlaysDesktopMarkers()
    {
        lock (TestEnv.EnvGate)
        {
            var env = SsgPath.SsgEnv();

            Assert.Equal("1", env["SSG_DESKTOP"]);
            Assert.Equal("csharp-winforms", env["SSG_DESKTOP_VARIANT"]);
        }
    }

    [Fact]
    public void SsgEnv_CopiesExistingEnvironment()
    {
        lock (TestEnv.EnvGate)
        {
            using var scope = new EnvScope("SSD_TEST_MARKER");
            var marker = Guid.NewGuid().ToString("N");
            scope.Set("SSD_TEST_MARKER", marker);

            var env = SsgPath.SsgEnv();

            Assert.True(env.ContainsKey("SSD_TEST_MARKER"));
            Assert.Equal(marker, env["SSD_TEST_MARKER"]);
        }
    }

    [Fact]
    public void SsgEnv_KeyLookupIsCaseInsensitive()
    {
        lock (TestEnv.EnvGate)
        {
            var env = SsgPath.SsgEnv();

            Assert.True(env.ContainsKey("ssg_desktop"));
            Assert.True(env.ContainsKey("SSG_DESKTOP_VARIANT"));
        }
    }

    [Fact]
    public void SsgEnv_SetsSupervisorMarker_DesktopWindows()
    {
        lock (TestEnv.EnvGate)
        {
            var env = SsgPath.SsgEnv();

            Assert.Equal("desktop-windows", env["SSG_SUPERVISOR"]);
        }
    }

    [Fact]
    public void ResolveBundledOrCacheOnly_SkipsOverride_EvenWhenSsgBinIsSet()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("bundled-only-skips-override");
            using var env = new EnvScope("SSG_BIN", "PATH");

            var overridePath = Path.Combine(home.HomeDir, "override-ssg.exe");
            File.WriteAllText(overridePath, "stub");
            env.Set("SSG_BIN", overridePath);

            var binDir = Path.Combine(home.HomeDir, "bin");
            Directory.CreateDirectory(binDir);
            var cached = Path.Combine(binDir, SsgPath.SsgBinName);
            File.WriteAllText(cached, "stub");
            env.Set("PATH", home.HomeDir);

            Assert.Equal(overridePath, SsgPath.ResolveSsgBinary());
            Assert.Equal(cached, SsgPath.ResolveBundledOrCacheOnly());
        }
    }
}
