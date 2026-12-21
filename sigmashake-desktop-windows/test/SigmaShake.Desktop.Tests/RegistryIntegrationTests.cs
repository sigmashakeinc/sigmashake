using System;
using Microsoft.Win32;
using SigmaShake.Desktop.Integration;
using Xunit;
using RegistryHive = SigmaShake.Desktop.Integration.RegistryHive;

namespace SigmaShake.Desktop.Tests;

public sealed class RegistryIntegrationTests
{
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

    private static string? RunValueUnder(RegistryKey baseKey)
    {
        using var run = baseKey.OpenSubKey(
            @"Software\Microsoft\Windows\CurrentVersion\Run", writable: false);
        return run?.GetValue("SigmaShakeDesktop") as string;
    }

    private static string? SchemeCommandUnder(RegistryKey baseKey)
    {
        using var cmd = baseKey.OpenSubKey(
            @"Software\Classes\sigmashake\shell\open\command", writable: false);
        return cmd?.GetValue(null) as string;
    }

    private static string? ExtProgIdUnder(RegistryKey baseKey)
    {
        using var ext = baseKey.OpenSubKey(@"Software\Classes\.rules", writable: false);
        return ext?.GetValue(null) as string;
    }

    [Fact]
    public void Autostart_Status_WhenAbsent_IsDisabled()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("autostart-absent", _ =>
            {
                var status = Autostart.Status();
                Assert.False(status.Enabled);
                Assert.Null(status.Artifact);
                Assert.Null(status.Preference);
                Assert.Equal("hkcu-run", status.Method);
                Assert.Equal("HKCU Run value absent", status.Message);
            });
        }
    }

    [Fact]
    public void Autostart_SetEnabledTrue_WritesRunValue_AndPref()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("autostart-enable", baseKey =>
            {
                var result = Autostart.SetEnabled(true);

                Assert.True(result.Enabled);
                Assert.Equal(true, result.Preference);
                Assert.NotNull(result.Artifact);

                var status = Autostart.Status();
                Assert.True(status.Enabled);
                Assert.Equal(true, status.Preference);
                Assert.NotNull(status.Artifact);

                var runValue = RunValueUnder(baseKey);
                Assert.NotNull(runValue);
                Assert.StartsWith("\"", runValue);
                Assert.EndsWith("\"", runValue);
            });
        }
    }

    [Fact]
    public void Autostart_SetEnabledFalse_RemovesRunValue_AndPref()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("autostart-disable", baseKey =>
            {
                Autostart.SetEnabled(true);
                Assert.NotNull(RunValueUnder(baseKey));

                var result = Autostart.SetEnabled(false);
                Assert.False(result.Enabled);
                Assert.Equal(false, result.Preference);

                Assert.False(Autostart.Status().Enabled);
                Assert.Null(RunValueUnder(baseKey));
            });
        }
    }

    [Fact]
    public void Autostart_SetEnabledFalse_WhenAlreadyAbsent_IsDisabledNoThrow()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("autostart-disable-noop", baseKey =>
            {
                var result = Autostart.SetEnabled(false);
                Assert.False(result.Enabled);
                Assert.Equal(false, result.Preference);
                Assert.Equal("reg delete OK", result.Message);
                Assert.Null(RunValueUnder(baseKey));
            });
        }
    }

    [Fact]
    public void Autostart_EnsureFirstRun_OnCleanPrefs_StaysDisabled_AndRecordsNoConsent()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("autostart-firstrun", baseKey =>
            {
                var (firstRun, status) = Autostart.EnsureFirstRun();

                Assert.True(firstRun);
                Assert.False(status.Enabled);
                Assert.Null(status.Preference);
                Assert.Null(RunValueUnder(baseKey));
            });
        }
    }

    [Fact]
    public void Autostart_EnsureFirstRun_RepeatedCalls_OnCleanPrefs_NeverEnables()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("autostart-firstrun-2x", baseKey =>
            {
                var first = Autostart.EnsureFirstRun();
                Assert.True(first.FirstRun);
                Assert.False(first.Status.Enabled);

                var second = Autostart.EnsureFirstRun();
                Assert.True(second.FirstRun);
                Assert.False(second.Status.Enabled);
                Assert.Null(Autostart.Status().Preference);
                Assert.Null(RunValueUnder(baseKey));
            });
        }
    }

    [Fact]
    public void Autostart_EnsureFirstRun_AfterExplicitConsent_StaysEnabled_AcrossRelaunch()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("autostart-consent-then-relaunch", baseKey =>
            {
                var consent = Autostart.SetEnabled(true);
                Assert.True(consent.Enabled);
                Assert.NotNull(RunValueUnder(baseKey));

                var (firstRun, status) = Autostart.EnsureFirstRun();
                Assert.False(firstRun);
                Assert.True(status.Enabled);
                Assert.NotNull(RunValueUnder(baseKey));
            });
        }
    }

    [Fact]
    public void Autostart_EnsureFirstRun_HonorsRecordedPrefOff_WithoutEnabling()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("autostart-pref-off", baseKey =>
            {
                Autostart.SetEnabled(false);
                Assert.Null(RunValueUnder(baseKey));

                var (firstRun, status) = Autostart.EnsureFirstRun();
                Assert.False(firstRun);
                Assert.False(status.Enabled);
                Assert.Null(RunValueUnder(baseKey));
            });
        }
    }

    [Fact]
    public void Autostart_EnsureFirstRun_RepairsMissingArtifact_WhenPrefOn()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("autostart-repair", baseKey =>
            {
                Autostart.SetEnabled(true);
                using (var run = baseKey.OpenSubKey(
                    @"Software\Microsoft\Windows\CurrentVersion\Run", writable: true))
                {
                    run!.DeleteValue("SigmaShakeDesktop", throwOnMissingValue: false);
                }
                Assert.Null(RunValueUnder(baseKey));

                var (firstRun, status) = Autostart.EnsureFirstRun();
                Assert.False(firstRun);
                Assert.True(status.Enabled);
                Assert.NotNull(RunValueUnder(baseKey));
            });
        }
    }

    [Fact]
    public void Autostart_MarkNotified_RoundTrips()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("autostart-notify", _ =>
            {
                Assert.False(Autostart.AlreadyNotified());
                Autostart.MarkNotified();
                Assert.True(Autostart.AlreadyNotified());
            });
        }
    }

    [Fact]
    public void DeepLink_Status_BeforeRegister_IsNotRegistered()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("deeplink-absent", _ =>
            {
                var status = DeepLink.Status();
                Assert.False(status.Registered);
                Assert.Null(status.Artifact);
                Assert.Equal("hkcu-classes", status.Method);
            });
        }
    }

    [Fact]
    public void DeepLink_Register_RecordsSchemeUnderHive_AndStatusReportsRegistered()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("deeplink-register", baseKey =>
            {
                var result = DeepLink.Register();
                Assert.True(result.Registered);
                Assert.NotNull(result.Artifact);

                var status = DeepLink.Status();
                Assert.True(status.Registered);
                Assert.NotNull(status.Artifact);

                var cmd = SchemeCommandUnder(baseKey);
                Assert.NotNull(cmd);
                Assert.Contains("%1", cmd);

                using var root = baseKey.OpenSubKey(@"Software\Classes\sigmashake");
                Assert.StartsWith("URL:", root!.GetValue(null) as string);
                Assert.Equal("", root.GetValue("URL Protocol") as string);
            });
        }
    }

    [Fact]
    public void DeepLink_EnsureRegistered_WhenAbsent_Registers()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("deeplink-ensure", baseKey =>
            {
                Assert.False(DeepLink.Status().Registered);

                var result = DeepLink.EnsureRegistered();
                Assert.True(result.Registered);
                Assert.NotNull(SchemeCommandUnder(baseKey));
            });
        }
    }

    [Fact]
    public void DeepLink_EnsureRegistered_WhenAlreadyRegistered_IsIdempotent()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("deeplink-ensure-idem", _ =>
            {
                var first = DeepLink.EnsureRegistered();
                Assert.True(first.Registered);

                var second = DeepLink.EnsureRegistered();
                Assert.True(second.Registered);
                Assert.Equal(first.Artifact, second.Artifact);
            });
        }
    }

    [Fact]
    public void DeepLink_Unregister_RemovesScheme()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("deeplink-unregister", baseKey =>
            {
                DeepLink.Register();
                Assert.True(DeepLink.Status().Registered);

                var result = DeepLink.Unregister();
                Assert.False(result.Registered);
                Assert.NotNull(result.Artifact);

                Assert.False(DeepLink.Status().Registered);
                Assert.Null(SchemeCommandUnder(baseKey));
            });
        }
    }

    [Fact]
    public void DeepLink_Unregister_WhenAbsent_IsNotRegisteredNoThrow()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("deeplink-unregister-absent", _ =>
            {
                var result = DeepLink.Unregister();
                Assert.False(result.Registered);
                Assert.Contains("removed", result.Message);
            });
        }
    }

    [Fact]
    public void FileAssociation_StatusWin32_BeforeRegister_IsNotRegistered()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("fileassoc-absent", _ =>
            {
                var status = FileAssociation.StatusWin32();
                Assert.False(status.Registered);
                Assert.Equal("hkcu-classes", status.Method);
            });
        }
    }

    [Fact]
    public void FileAssociation_RegisterWin32_RecordsAssociationUnderHive()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("fileassoc-register", baseKey =>
            {
                var result = FileAssociation.RegisterWin32();
                Assert.True(result.Registered);

                Assert.Equal("SigmaShake.Rules", ExtProgIdUnder(baseKey));

                using var cmd = baseKey.OpenSubKey(
                    @"Software\Classes\SigmaShake.Rules\shell\open\command");
                Assert.Contains("%1", cmd!.GetValue(null) as string);
                using var prog = baseKey.OpenSubKey(@"Software\Classes\SigmaShake.Rules");
                Assert.Equal("SigmaShake Rule", prog!.GetValue(null) as string);
                Assert.Equal(
                    "SigmaShake Rule", prog.GetValue("FriendlyTypeName") as string);

                Assert.True(FileAssociation.StatusWin32().Registered);
            });
        }
    }

    [Fact]
    public void FileAssociation_EnsureRegistered_WhenAbsent_Registers()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("fileassoc-ensure", baseKey =>
            {
                Assert.False(FileAssociation.StatusWin32().Registered);

                var result = FileAssociation.EnsureRegistered();
                Assert.True(result.Registered);
                Assert.Equal("SigmaShake.Rules", ExtProgIdUnder(baseKey));
            });
        }
    }

    [Fact]
    public void FileAssociation_EnsureRegistered_WhenAlreadyRegistered_IsIdempotent()
    {
        lock (TestEnv.EnvGate)
        {
            WithIsolatedHive("fileassoc-ensure-idem", _ =>
            {
                var first = FileAssociation.EnsureRegistered();
                Assert.True(first.Registered);

                var second = FileAssociation.EnsureRegistered();
                Assert.True(second.Registered);
            });
        }
    }
}
