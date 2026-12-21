using System;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Net.Http;
using System.Threading;
using Microsoft.Win32;
using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Update;
using Xunit;
using RegistryHive = SigmaShake.Desktop.Integration.RegistryHive;

namespace SigmaShake.Desktop.Tests;

public sealed class DeepenCoverageTests
{

    [Fact]
    public void Updater_Start_ArmsTimers_ThenStop_NoNetwork_NoThrow()
    {
        var updater = new Updater(() => null, () => { }, new ThrowingHandler(), manifestGate: UpdaterTestGates.AllowAll);
        try
        {
            var ex = Record.Exception(() => updater.Start());
            Assert.Null(ex);
        }
        finally
        {
            updater.Stop();
        }
    }

    [Fact]
    public void Updater_Start_AfterStop_IsNoOp_DisposedGuard()
    {
        var updater = new Updater(() => null, () => { }, new ThrowingHandler(), manifestGate: UpdaterTestGates.AllowAll);
        updater.Stop();

        var ex = Record.Exception(() => updater.Start());
        Assert.Null(ex);

        updater.Stop();
    }

    [Fact]
    public void Updater_DefaultCtor_NoHandlerNoLauncher_BuildsProductionTransport()
    {
        var updater = new Updater(() => null, () => { });
        try
        {
            Assert.False(updater.UpdateReadyToApply);
            Assert.Null(updater.PendingVersion);
        }
        finally
        {
            updater.Stop();
        }
    }

    private sealed class ThrowingHandler : HttpMessageHandler
    {
        protected override System.Threading.Tasks.Task<HttpResponseMessage> SendAsync(
            HttpRequestMessage request, CancellationToken cancellationToken) =>
            throw new InvalidOperationException("no network in Start()/ctor coverage tests");
    }

    [Fact]
    public void Autostart_Status_MalformedPrefsFile_RecoversToNullPreference()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("dc-autostart-malformed");
            File.WriteAllText(home.Path("desktop-prefs.json"), "{ not valid json :::");

            var status = Autostart.Status();
            Assert.Null(status.Preference);
            Assert.Equal("hkcu-run", status.Method);
        }
    }

    [Fact]
    public void Autostart_AlreadyNotified_MalformedPrefsFile_IsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("dc-autostart-notify-malformed");
            File.WriteAllText(home.Path("desktop-prefs.json"), "}}garbage{{");

            Assert.False(Autostart.AlreadyNotified());
        }
    }

    [Fact]
    public void Autostart_Load_JsonNullLiteral_RecoversToEmptyPrefs()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("dc-autostart-nullliteral");
            File.WriteAllText(home.Path("desktop-prefs.json"), "null");

            var status = Autostart.Status();
            Assert.Null(status.Preference);
            Assert.False(Autostart.AlreadyNotified());
        }
    }

    [Fact]
    public void Autostart_Status_RecordedPrefOn_RunValueAbsent_SurfacesPrefButDisabled()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("dc-autostart-prefon-noartifact", _ =>
            {
                File.WriteAllText(
                    Autostart_PrefsPath(),
                    "{\"autostart\":true}");

                var status = Autostart.Status();
                Assert.Equal(true, status.Preference);
                Assert.False(status.Enabled);
                Assert.Null(status.Artifact);
                Assert.Equal("HKCU Run value absent", status.Message);
            });
        }
    }

    [Fact]
    public void DeepLink_Status_WhenHiveThrows_ReturnsNotRegistered_NoThrow()
    {
        lock (TestEnv.EnvGate)
        {
            WithThrowingHive(() =>
            {
                var status = DeepLink.Status();
                Assert.False(status.Registered);
                Assert.Null(status.Artifact);
                Assert.Contains("status read failed", status.Message);
            });
        }
    }

    [Fact]
    public void DeepLink_Register_WhenHiveThrows_ReturnsNotRegistered_NoThrow()
    {
        lock (TestEnv.EnvGate)
        {
            WithThrowingHive(() =>
            {
                var result = DeepLink.Register();
                Assert.False(result.Registered);
                Assert.NotNull(result.Artifact);
                Assert.Contains("reg add failed", result.Message);
            });
        }
    }

    [Fact]
    public void DeepLink_Unregister_WhenHiveThrows_ReturnsNotRegistered_NoThrow()
    {
        lock (TestEnv.EnvGate)
        {
            WithThrowingHive(() =>
            {
                var result = DeepLink.Unregister();
                Assert.False(result.Registered);
                Assert.Contains("reg delete", result.Message);
            });
        }
    }

    [Fact]
    public void DeepLink_EnsureRegistered_WhenHiveThrows_FallsThroughToRegisterCatch()
    {
        lock (TestEnv.EnvGate)
        {
            WithThrowingHive(() =>
            {
                var result = DeepLink.EnsureRegistered();
                Assert.False(result.Registered);
            });
        }
    }

    [Fact]
    public void FileAssociation_StatusWin32_WhenHiveThrows_ReturnsNotRegistered_NoThrow()
    {
        lock (TestEnv.EnvGate)
        {
            WithThrowingHive(() =>
            {
                var status = FileAssociation.StatusWin32();
                Assert.False(status.Registered);
                Assert.Contains("status read failed", status.Message);
            });
        }
    }

    [Fact]
    public void FileAssociation_RegisterWin32_WhenHiveThrows_ReturnsNotRegistered_NoThrow()
    {
        lock (TestEnv.EnvGate)
        {
            WithThrowingHive(() =>
            {
                var result = FileAssociation.RegisterWin32();
                Assert.False(result.Registered);
                Assert.Contains("reg add failed", result.Message);
            });
        }
    }

    [Fact]
    public void FileAssociation_EnsureRegistered_WhenHiveThrows_NeverThrows_FoldsToNotRegistered()
    {
        lock (TestEnv.EnvGate)
        {
            WithThrowingHive(() =>
            {
                var ex = Record.Exception(() =>
                {
                    var result = FileAssociation.EnsureRegistered();
                    Assert.False(result.Registered);
                });
                Assert.Null(ex);
            });
        }
    }

    [Fact]
    public void SingleInstance_Acquire_LiveNonDesktopOwner_ReclaimsAndReturnsTrue()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("dc-si-live-nondesktop");
            var path = home.Path("desktop.lock");

            using var idle = StartIdleChild();
            try
            {
                File.WriteAllText(
                    path,
                    idle.Id.ToString(CultureInfo.InvariantCulture));

                Assert.True(SingleInstance.Acquire());
                Assert.Equal(
                    Environment.ProcessId.ToString(CultureInfo.InvariantCulture),
                    File.ReadAllText(path).Trim());
            }
            finally
            {
                SingleInstance.Release();
                try { if (!idle.HasExited) idle.Kill(); } catch { }
            }
        }
    }

    private static string Autostart_PrefsPath() =>
        Path.Combine(SigmaShake.Desktop.Core.Paths.SigmashakeHome(), "desktop-prefs.json");

    private const string TestRootParent = @"Software\SigmaShakeDesktopTests";

    private static void WithIsolatedHive(string tag, Action<RegistryKey> body)
    {
        using var home = new TempHomeScope(tag);
        var relPath = $@"{TestRootParent}\{Guid.NewGuid():N}";
        var baseKey = Registry.CurrentUser.CreateSubKey(relPath, writable: true);
        try
        {
            RegistryHive.CurrentUser = () => baseKey;
            body(baseKey);
        }
        finally
        {
            RegistryHive.CurrentUser = () => Registry.CurrentUser;
            baseKey.Dispose();
            try
            {
                Registry.CurrentUser.DeleteSubKeyTree(relPath, throwOnMissingSubKey: false);
            }
            catch
            {
            }
        }
    }

    private static void WithThrowingHive(Action body)
    {
        using var home = new TempHomeScope("dc-throwing-hive");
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

    private static Process StartIdleChild()
    {
        var psi = new ProcessStartInfo("cmd.exe")
        {
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardInput = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
        };
        var p = Process.Start(psi)!;
        for (int i = 0; i < 100 && ProcQuery.ProcessSignalable(p.Id) != ProcQuery.Liveness.Alive; i++)
            Thread.Sleep(10);
        return p;
    }
}
