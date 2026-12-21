using System;
using System.IO;
using System.Linq;
using System.Text.Json;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Ui;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class NotificationPreferenceTests
{
    private static string PrefsPath() =>
        Path.Combine(Paths.SigmashakeHome(), "desktop-prefs.json");

    private static int CountDeliveries(int attempts)
    {
        var shown = 0;
        for (var i = 0; i < attempts; i++)
        {
            NotificationPreference.Deliver(() => shown++);
        }

        return shown;
    }

    [Fact]
    public void Default_NoPrefsFile_IsOn()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("notif-default");
            Assert.False(File.Exists(PrefsPath()));
            Assert.True(NotificationPreference.IsEnabled());
        }
    }

    [Fact]
    public void Default_MalformedPrefsFile_IsOn()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("notif-malformed");
            File.WriteAllText(PrefsPath(), "{ not json");
            Assert.True(NotificationPreference.IsEnabled());
        }
    }

    [Fact]
    public void Default_PrefsFileWithoutTheKey_IsOn()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("notif-nokey");
            File.WriteAllText(PrefsPath(), "{\"autostart\": true}");
            Assert.True(NotificationPreference.IsEnabled());
        }
    }

    [Fact]
    public void SetEnabled_StoresTheChoiceUnderTheNotificationsKey()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("notif-key");
            NotificationPreference.SetEnabled(false);

            using var doc = JsonDocument.Parse(File.ReadAllText(PrefsPath()));
            Assert.False(doc.RootElement.GetProperty("notifications").GetBoolean());
        }
    }

    [Fact]
    public void Deliver_WhenOn_RunsTheBalloon()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("notif-deliver-on");
            Assert.Equal(3, CountDeliveries(3));
        }
    }

    [Fact]
    public void Deliver_WhenOff_ShowsNothing_AndReportsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("notif-deliver-off");
            NotificationPreference.SetEnabled(false);

            var shown = 0;
            var ran = NotificationPreference.Deliver(() => shown++);

            Assert.False(ran);
            Assert.Equal(0, shown);
            Assert.Equal(0, CountDeliveries(5));
        }
    }

    [Fact]
    public void TurnOffThenOn_RestoresBalloons()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("notif-reversible");

            NotificationPreference.SetEnabled(false);
            Assert.Equal(0, CountDeliveries(2));

            NotificationPreference.SetEnabled(true);
            Assert.True(NotificationPreference.IsEnabled());
            Assert.Equal(2, CountDeliveries(2));
        }
    }

    [Fact]
    public void Choice_SurvivesARestart_ReadFromDiskOnly()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("notif-restart");
            NotificationPreference.SetEnabled(false);

            var saved = File.ReadAllText(PrefsPath());
            using var second = new TempHomeScope("notif-restart-2");
            Assert.True(NotificationPreference.IsEnabled());
            File.WriteAllText(PrefsPath(), saved);

            Assert.False(NotificationPreference.IsEnabled());
            Assert.Equal(0, CountDeliveries(1));
        }
    }

    [Fact]
    public void SetEnabled_KeepsTheOtherKeysOfThePrefsFile()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("notif-coexist");
            File.WriteAllText(
                PrefsPath(),
                "{\"autostart\": true, \"autostartNotified\": true, \"windowOpacity\": 0.8}");

            NotificationPreference.SetEnabled(false);

            using var doc = JsonDocument.Parse(File.ReadAllText(PrefsPath()));
            var root = doc.RootElement;
            Assert.True(root.GetProperty("autostart").GetBoolean());
            Assert.True(root.GetProperty("autostartNotified").GetBoolean());
            Assert.Equal(0.8, root.GetProperty("windowOpacity").GetDouble());
            Assert.False(root.GetProperty("notifications").GetBoolean());
        }
    }

    private static string AppDir()
    {
        var dir = AppContext.BaseDirectory;
        for (var i = 0; i < 12 && dir is not null; i++)
        {
            if (File.Exists(Path.Combine(dir, "SigmaShakeDesktop.sln")))
            {
                return Path.Combine(dir, "src", "SigmaShake.Desktop");
            }

            dir = Path.GetDirectoryName(dir);
        }

        throw new InvalidOperationException("project root (SigmaShakeDesktop.sln) not found");
    }

    [Fact]
    public void OnlyTheTwoBalloonHosts_CallShowBalloonTip_AndBothUseTheGate()
    {
        var sep = Path.DirectorySeparatorChar;
        var hosts = new[]
        {
            Path.Combine(AppDir(), "Ui", "Toasts.cs"),
            Path.Combine(AppDir(), "Ui", "TrayController.cs"),
        };

        var callers = Directory.GetFiles(AppDir(), "*.cs", SearchOption.AllDirectories)
            .Where(f => !f.Contains($"{sep}obj{sep}") && !f.Contains($"{sep}bin{sep}"))
            .Where(f => File.ReadAllText(f).Contains(".ShowBalloonTip("))
            .OrderBy(f => f)
            .ToArray();

        Assert.Equal(hosts.OrderBy(f => f).ToArray(), callers);
        foreach (var host in hosts)
        {
            Assert.Contains("NotificationPreference.Deliver(", File.ReadAllText(host));
        }
    }

    [Fact]
    public void PendingApproval_StaysVisible_WhenNotificationsAreOff()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("notif-pending");
            NotificationPreference.SetEnabled(false);

            var items = Menus.BuildTrayMenu(
                new TrayMenuState(AppInfo.Version, null, null, PendingCount: 2));
            var row = Assert.Single(
                items.OfType<TrayButton>().Where(b => b.Action == "pending-approval"));
            Assert.Equal("2 pending approvals - Open Dashboard", row.Label);

            Assert.True(TrayPulse.ShouldPulse(2));
        }
    }

    [Fact]
    public void SecurityAlert_WhenNotificationsAreOff_StillShows()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("notif-alert-off");
            NotificationPreference.SetEnabled(false);

            var shown = 0;
            var ran = NotificationPreference.DeliverSecurityAlert(() => shown++);

            Assert.True(ran);
            Assert.Equal(1, shown);
            Assert.False(NotificationPreference.Deliver(() => shown++));
            Assert.Equal(1, shown);
        }
    }

    [Fact]
    public void SecurityAlert_WhenNotificationsAreOn_Shows()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("notif-alert-on");
            var shown = 0;
            Assert.True(NotificationPreference.DeliverSecurityAlert(() => shown++));
            Assert.Equal(1, shown);
        }
    }

    [Fact]
    public void SecurityAlert_DoesNotChangeTheStoredChoice()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("notif-alert-keeps-choice");
            NotificationPreference.SetEnabled(false);
            NotificationPreference.DeliverSecurityAlert(() => { });
            Assert.False(NotificationPreference.IsEnabled());
        }
    }

    [Fact]
    public void ToggleNote_NamesTheSecurityAlerts_InPlainAsciiWords()
    {
        var note = NotificationPreference.SecurityAlertsNote;
        Assert.Contains("Config Guard", note);
        Assert.Contains("Memory Guard", note);
        Assert.Contains("always show", note);
        Assert.All(note, c => Assert.True(c < 128));
    }

    [Fact]
    public void GuardBalloons_UseTheSecurityAlertPath_AndTheMenuItemCarriesTheNote()
    {
        var app = File.ReadAllText(Path.Combine(AppDir(), "DesktopApp.cs"));
        foreach (var (body, click) in new[]
        {
            ("AI-agent config tamper detected", "config-guard"),
            ("AI-agent memory tamper detected", "memory-guard"),
        })
        {
            var at = app.IndexOf(body, StringComparison.Ordinal);
            Assert.True(at >= 0, $"missing balloon: {body}");
            var call = app.Substring(at, 200);
            Assert.Contains($"clickAction: \"{click}\"", call);
            Assert.Contains("securityAlert: true", call);
        }

        var tray = File.ReadAllText(Path.Combine(AppDir(), "Ui", "TrayController.cs"));
        Assert.Contains("NotificationPreference.DeliverSecurityAlert(", tray);
        Assert.Contains("ToolTipText = NotificationPreference.SecurityAlertsNote", tray);
        Assert.Contains("AccessibleDescription = NotificationPreference.SecurityAlertsNote", tray);
    }
}
