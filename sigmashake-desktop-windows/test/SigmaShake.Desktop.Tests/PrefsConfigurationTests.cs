using System;
using System.IO;
using System.Text.Json;
using Microsoft.Win32;
using SigmaShake.Desktop.Integration;
using Xunit;
using RegistryHive = SigmaShake.Desktop.Integration.RegistryHive;

namespace SigmaShake.Desktop.Tests;

public sealed class PrefsConfigurationTests
{
    private const string TestRootParent = @"Software\SigmaShakeDesktopTests";

    private static void WithIsolatedHive(string tag, Action body)
    {
        using var home = new TempHomeScope(tag);
        var relPath = $@"{TestRootParent}\{Guid.NewGuid():N}";
        var baseKey = Registry.CurrentUser.CreateSubKey(relPath, writable: true);
        var saved = RegistryHive.CurrentUser;
        try
        {
            RegistryHive.CurrentUser = () => baseKey;
            body();
        }
        finally
        {
            RegistryHive.CurrentUser = saved;
            baseKey.Dispose();
            try { Registry.CurrentUser.DeleteSubKeyTree(relPath, throwOnMissingSubKey: false); }
            catch { }
        }
    }

    private static string PrefsPathUnder() =>
        Path.Combine(SigmaShake.Desktop.Core.Paths.SigmashakeHome(), "desktop-prefs.json");

    [Fact]
    public void AutostartPref_EnableThenReload_PersistsTrue()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("cfg-autostart-on", () =>
            {
                Autostart.SetEnabled(true);

                var status = Autostart.Status();
                Assert.True(status.Preference);
                Assert.True(status.Enabled);
                Assert.Equal("hkcu-run", status.Method);
            });
        }
    }

    [Fact]
    public void AutostartPref_DisableThenReload_PersistsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("cfg-autostart-off", () =>
            {
                Autostart.SetEnabled(true);
                Autostart.SetEnabled(false);

                var status = Autostart.Status();
                Assert.False(status.Preference);
                Assert.False(status.Enabled);
                Assert.Null(status.Artifact);
            });
        }
    }

    [Fact]
    public void AutostartPref_OnDiskShape_IsCamelCase()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("cfg-autostart-shape", () =>
            {
                Autostart.SetEnabled(true);

                var path = PrefsPathUnder();
                Assert.True(File.Exists(path));
                using var doc = JsonDocument.Parse(File.ReadAllText(path));
                var root = doc.RootElement;
                Assert.True(root.GetProperty("autostart").GetBoolean());
                Assert.False(root.TryGetProperty("Autostart", out _));
            });
        }
    }

    [Fact]
    public void EnsureFirstRun_NoPriorPref_StaysOff_AndRecordsNoPreference()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("cfg-firstrun", () =>
            {
                var (firstRun, status) = Autostart.EnsureFirstRun();

                Assert.True(firstRun);
                Assert.Null(status.Preference);
                Assert.False(status.Enabled);
                Assert.Null(Autostart.Status().Preference);
            });
        }
    }

    [Fact]
    public void EnsureFirstRun_SecondCall_HonorsExistingPref_NotFirstRun()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("cfg-firstrun-2nd", () =>
            {
                Autostart.SetEnabled(false);

                var (firstRun, status) = Autostart.EnsureFirstRun();
                Assert.False(firstRun);
                Assert.False(status.Preference);
            });
        }
    }

    [Fact]
    public void NotifiedFlag_RoundTrips_AcrossReload()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("cfg-notified", () =>
            {
                Assert.False(Autostart.AlreadyNotified());
                Autostart.MarkNotified();
                Assert.True(Autostart.AlreadyNotified());
            });
        }
    }

    [Fact]
    public void NotifiedFlag_DoesNotClobberAutostartPref()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("cfg-notified-merge", () =>
            {
                Autostart.SetEnabled(true);
                Autostart.MarkNotified();

                Assert.True(Autostart.AlreadyNotified());
                Assert.True(Autostart.Status().Preference);
            });
        }
    }

    [Fact]
    public void MalformedPrefsFile_DegradesToNoPreference()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("cfg-malformed");
            File.WriteAllText(home.Path("desktop-prefs.json"), "{ not valid json ");

            Assert.Null(Autostart.Status().Preference);
            Assert.False(Autostart.AlreadyNotified());
        }
    }

    [Fact]
    public void WizardConfig_SaveThenLoad_RoundTripsAllFields()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("cfg-wizard");
            WizardState.Save(s =>
            {
                s.Profile = "developer";
                s.Agent = "claude-code";
                s.AuthCompleted = true;
                s.SetupCompleted = true;
            });

            var loaded = WizardState.Load();
            Assert.Equal("developer", loaded.Profile);
            Assert.Equal("claude-code", loaded.Agent);
            Assert.True(loaded.AuthCompleted);
            Assert.True(loaded.SetupCompleted);
            Assert.True(WizardState.IsComplete());
        }
    }

    [Fact]
    public void WizardConfig_PartialPatch_MergesNotClobbers()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("cfg-wizard-merge");
            WizardState.Save(s => s.Profile = "operator");
            WizardState.Save(s => s.Agent = "codex");

            var loaded = WizardState.Load();
            Assert.Equal("operator", loaded.Profile);
            Assert.Equal("codex", loaded.Agent);
        }
    }

    [Fact]
    public void WizardConfig_OnDiskShape_IsCamelCase()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("cfg-wizard-shape");
            WizardState.Save(s =>
            {
                s.Profile = "developer";
                s.SetupCompleted = true;
            });

            using var doc = JsonDocument.Parse(File.ReadAllText(home.Path("wizard.json")));
            var root = doc.RootElement;
            Assert.Equal("developer", root.GetProperty("profile").GetString());
            Assert.True(root.GetProperty("setupCompleted").GetBoolean());
            Assert.False(root.TryGetProperty("Profile", out _));
            Assert.False(root.TryGetProperty("SetupCompleted", out _));
        }
    }

    [Fact]
    public void WizardConfig_MissingFile_LoadsIncompleteDefault()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("cfg-wizard-missing");
            var loaded = WizardState.Load();
            Assert.Null(loaded.Profile);
            Assert.Null(loaded.Agent);
            Assert.Null(loaded.AuthCompleted);
            Assert.False(loaded.SetupCompleted);
            Assert.False(WizardState.IsComplete());
        }
    }

    [Fact]
    public void WizardConfig_MalformedFile_DegradesToIncompleteDefault()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("cfg-wizard-malformed");
            File.WriteAllText(home.Path("wizard.json"), "{ broken json ");
            Assert.False(WizardState.IsComplete());
            Assert.Null(WizardState.Load().Profile);
        }
    }
}
