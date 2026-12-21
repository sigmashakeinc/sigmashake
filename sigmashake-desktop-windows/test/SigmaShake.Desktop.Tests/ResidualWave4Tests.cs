using System;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Text;
using System.Text.Json;
using System.Threading;
using Microsoft.Win32;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Integration;
using Xunit;
using RegistryHive = SigmaShake.Desktop.Integration.RegistryHive;

namespace SigmaShake.Desktop.Tests;

public sealed class ResidualWave4Tests
{

    [Fact]
    public void Autostart_SetEnabledTrue_WhenHiveThrows_ReturnsDisabled_WithRegAddFailed()
    {
        lock (TestEnv.EnvGate)
        {
            WithThrowingHive(() =>
            {
                var result = Autostart.SetEnabled(true);

                Assert.False(result.Enabled);
                Assert.Equal(true, result.Preference);
                Assert.Null(result.Artifact);
                Assert.Contains("reg add failed", result.Message);

                Assert.Equal(true, Autostart.Status().Preference);
            });
        }
    }

    [Fact]
    public void Autostart_SetEnabledFalse_WhenHiveThrows_ReturnsDisabled_WithRegDeleteFailed()
    {
        lock (TestEnv.EnvGate)
        {
            WithThrowingHive(() =>
            {
                var result = Autostart.SetEnabled(false);

                Assert.False(result.Enabled);
                Assert.Equal(false, result.Preference);
                Assert.NotNull(result.Artifact);
                Assert.Contains("reg delete", result.Message);
                Assert.DoesNotContain("reg delete OK", result.Message);
            });
        }
    }

    [Fact]
    public void Autostart_Status_WhenHiveThrows_ReadsRunValueDefensively_IsDisabled()
    {
        lock (TestEnv.EnvGate)
        {
            WithThrowingHive(() =>
            {
                var status = Autostart.Status();
                Assert.False(status.Enabled);
                Assert.Null(status.Artifact);
                Assert.Null(status.Preference);
                Assert.Equal("HKCU Run value absent", status.Message);
            });
        }
    }

    [Fact]
    public void Autostart_MarkNotified_WhenPrefsFileLocked_FallsBackThenSwallows()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rw4-autostart-lockedprefs");
            var prefsPath = home.Path("desktop-prefs.json");
            File.WriteAllText(prefsPath, "{\"autostart\":true}");

            using (HoldFileOpen(prefsPath, FileShare.Read))
            {
                var ex = Record.Exception(() => Autostart.MarkNotified());
                Assert.Null(ex);
            }

            Assert.Empty(Directory.GetFiles(home.HomeDir, "desktop-prefs.json.*.tmp"));
        }
    }

    [Fact]
    public void UpdateState_MarkNotified_WhenStateFileLocked_FallsBackThenSwallows()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rw4-update-lockedsave");
            var path = home.Path("desktop-update-state.json");
            UpdateState.MarkNotified("hash-prior", "0.1.0");
            Assert.True(File.Exists(path));

            using (HoldFileOpen(path, FileShare.Read))
            {
                var ex = Record.Exception(() => UpdateState.MarkNotified("hash-new", "0.2.0"));
                Assert.Null(ex);
            }

            Assert.Empty(Directory.GetFiles(home.HomeDir, "desktop-update-state.json.*.tmp"));

            Assert.True(UpdateState.AlreadyNotified("hash-prior"));
            Assert.False(UpdateState.AlreadyNotified("hash-new"));
        }
    }

    [Fact]
    public void WizardState_Save_WhenStateFileLocked_FallsBackThenReturnsInMemoryValue()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rw4-wizard-lockedsave");
            var path = home.Path("wizard.json");
            WizardState.Save(s => s.Profile = "seed");
            Assert.True(File.Exists(path));

            WizardStateData merged;
            using (HoldFileOpen(path, FileShare.Read))
            {
                merged = WizardState.Save(s => s.SetupCompleted = true);
            }

            Assert.Equal("seed", merged.Profile);
            Assert.True(merged.SetupCompleted);

            Assert.Empty(Directory.GetFiles(home.HomeDir, "wizard.json.*.tmp"));

            Assert.False(WizardState.Load().SetupCompleted);
            Assert.Equal("seed", WizardState.Load().Profile);
        }
    }

    [Fact]
    public void ReadToken_FilePresentButUnreadable_HitsReadCatch_ReturnsEmpty()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rw4-token-locked");
            var path = home.Path("dashboard.token");
            File.WriteAllText(path, "{\"token\":\"unreadable\"}");

            using (HoldFileOpen(path, FileShare.None))
            {
                Assert.Equal("", TokenReader.ReadToken());
            }

            Assert.Equal("unreadable", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ResolveSsgBinary_FindsBundledBinary_NextToTheExe()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rw4-ssg-bundled");
            using var env = new EnvScope("SSG_BIN", "PATH", "HOME", "USERPROFILE", "SIGMASHAKE_DIR");
            env.Set("SSG_BIN", null);
            env.Set("SIGMASHAKE_DIR", null);
            env.Set("HOME", home.HomeDir);
            env.Set("USERPROFILE", home.HomeDir);
            env.Set("PATH", home.HomeDir);

            var binariesDir = Path.Combine(AppContext.BaseDirectory, "binaries");
            var bundled = Path.Combine(binariesDir, SsgPath.SsgBinName);
            var bundledHookw = Path.Combine(binariesDir, SsgPath.SsgHookwBinName);
            bool createdDir = !Directory.Exists(binariesDir);
            Assert.False(File.Exists(bundled));
            Assert.False(File.Exists(bundledHookw));
            try
            {
                Directory.CreateDirectory(binariesDir);
                File.WriteAllText(bundled, "stub-bundled-ssg");

                var resolved = SsgPath.ResolveSsgBinary();
                Assert.NotNull(resolved);
                Assert.Equal(
                    Path.GetFullPath(bundled),
                    Path.GetFullPath(resolved!),
                    ignoreCase: true);
            }
            finally
            {
                try { if (File.Exists(bundled)) File.Delete(bundled); } catch { }
                try { if (createdDir && Directory.Exists(binariesDir)) Directory.Delete(binariesDir); }
                catch { }
            }
        }
    }

    [Fact]
    public void ResolveSsgBinary_SsgBinOverrideWins_OverBundledBinary()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rw4-ssg-override-over-bundled");
            using var env = new EnvScope("SSG_BIN", "PATH");
            env.Set("PATH", home.HomeDir);

            var binariesDir = Path.Combine(AppContext.BaseDirectory, "binaries");
            var bundled = Path.Combine(binariesDir, SsgPath.SsgBinName);
            bool createdDir = !Directory.Exists(binariesDir);
            Assert.False(File.Exists(bundled));

            var overridePath = Path.Combine(home.HomeDir, "override-ssg.exe");
            File.WriteAllText(overridePath, "stub-override");
            env.Set("SSG_BIN", overridePath);
            try
            {
                Directory.CreateDirectory(binariesDir);
                File.WriteAllText(bundled, "stub-bundled");

                Assert.Equal(overridePath, SsgPath.ResolveSsgBinary());
            }
            finally
            {
                try { if (File.Exists(bundled)) File.Delete(bundled); } catch { }
                try { if (createdDir && Directory.Exists(binariesDir)) Directory.Delete(binariesDir); }
                catch { }
            }
        }
    }

    [Fact]
    public void SaveWindowFrame_RapidSecondSaveSameId_ReplacesPendingTimer_LastWins()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rw4-ws-debounce-replace");
            const string id = "rw4-debounce";

            var first = new WindowFrame(0, 0, 800, 600);
            var second = new WindowFrame(40, 50, 1024, 768);

            WindowState.SaveWindowFrame(id, first);
            WindowState.SaveWindowFrame(id, second);

            bool landed = WaitUntil(() => WindowState.LoadWindowFrame(id) is not null);
            Assert.True(landed, "coalesced debounce flush never landed");

            Assert.Equal(second, WindowState.LoadWindowFrame(id));
        }
    }

    [Fact]
    public void Acquire_WhenOwnerIsLiveDesktopProcess_ReturnsFalse_LeavesLockIntact()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rw4-si-live-desktop");
            var path = home.Path("desktop.lock");

            using var idle = StartIdleDesktopLikeChild();
            try
            {
                File.WriteAllText(path, idle.Id.ToString(CultureInfo.InvariantCulture));

                var cmd = ProcQuery.ProcessCmdline(idle.Id);
                Assert.NotNull(cmd);
                Assert.True(SingleInstance.IsSigmaShakeDesktopCmdline(cmd!));

                Assert.False(SingleInstance.Acquire());

                Assert.True(File.Exists(path));
                Assert.Equal(
                    idle.Id.ToString(CultureInfo.InvariantCulture),
                    File.ReadAllText(path).Trim());
            }
            finally
            {
                SingleInstance.Release();
                try { if (!idle.HasExited) idle.Kill(); } catch { }
            }
        }
    }

    private const string TestRootParent = @"Software\SigmaShakeDesktopTests";

    private static void WithThrowingHive(Action body)
    {
        using var home = new TempHomeScope("rw4-throwing-hive");
        try
        {
            RegistryHive.CurrentUser =
                () => throw new InvalidOperationException("registry unavailable (test)");
            body();
        }
        finally
        {
            RegistryHive.CurrentUser = () => Registry.CurrentUser;
        }
    }

    private static FileStream HoldFileOpen(string path, FileShare share) =>
        new(path, FileMode.Open, FileAccess.Read, share);

    private static bool WaitUntil(Func<bool> predicate)
    {
        var deadline = DateTime.UtcNow.AddMilliseconds(5000);
        while (DateTime.UtcNow < deadline)
        {
            if (predicate()) return true;
            Thread.Sleep(25);
        }
        return predicate();
    }

    private static Process StartIdleDesktopLikeChild()
    {
        var psi = new ProcessStartInfo("cmd.exe")
        {
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardInput = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
        };
        psi.ArgumentList.Add("/k");
        psi.ArgumentList.Add("rem");
        psi.ArgumentList.Add("com.sigmashake.desktop");

        var p = Process.Start(psi)!;
        for (int i = 0;
             i < 100 &&
             (ProcQuery.ProcessSignalable(p.Id) != ProcQuery.Liveness.Alive ||
              ProcQuery.ProcessCmdline(p.Id) is null);
             i++)
        {
            Thread.Sleep(10);
        }
        return p;
    }
}
