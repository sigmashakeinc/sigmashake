#nullable enable

using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Text.Json;
using System.Threading;
using System.Threading.Tasks;
using System.Windows.Forms;
using System.Xml;

using Microsoft.Win32;

using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Rpc;
using SigmaShake.Desktop.Ui;

using Ssfw;

using Xunit;

using NotificationSetting = Windows.UI.Notifications.NotificationSetting;

using RegistryHive = SigmaShake.Desktop.Integration.RegistryHive;

namespace SigmaShake.Desktop.Tests;

[Collection("DaemonPorts")]
public sealed class ParityCellsTests
{
    private static void RunSta(Action body)
    {
        Exception? failure = null;
        var thread = new Thread(() =>
        {
            try { body(); }
            catch (Exception e) { failure = e; }
        });
        thread.SetApartmentState(ApartmentState.STA);
        thread.IsBackground = true;
        thread.Start();
        Assert.True(thread.Join(TimeSpan.FromSeconds(20)), "the STA body did not finish");
        if (failure != null) throw failure;
    }

    private static Func<string, string?> Env(params (string Key, string Value)[] pairs) =>
        key => pairs.FirstOrDefault(p => p.Key == key).Value;

    [Theory]
    [InlineData("on", "on")]
    [InlineData(" ON ", "on")]
    [InlineData("Off", "off")]
    [InlineData("off\n", "off")]
    [InlineData("yes", "")]
    [InlineData("", "")]
    [InlineData(null, "")]
    public void GpuAccel_Normalize(string? raw, string want) => Assert.Equal(want, GpuAccel.Normalize(raw));

    [Fact]
    public void GpuAccel_EnvironmentWinsOverTheSavedChoice()
    {
        Assert.Equal("on", GpuAccel.Resolve(Env((GpuAccel.EnvVar, "on")), "off"));
        Assert.Equal("off", GpuAccel.Resolve(Env((GpuAccel.EnvVar, "OFF")), "on"));
        Assert.Equal("off", GpuAccel.Resolve(Env(), "off"));
        Assert.Equal("on", GpuAccel.Resolve(Env(), "on"));
        Assert.Equal("off", GpuAccel.Resolve(Env((GpuAccel.EnvVar, "maybe")), "off"));
        Assert.Equal("", GpuAccel.Resolve(Env(), null));
    }

    [Fact]
    public void GpuAccel_OnlyOffNeedsABrowserArgument()
    {
        Assert.Equal("--disable-gpu", GpuAccel.BrowserArguments(Env(), "off"));
        Assert.Equal("--disable-gpu", GpuAccel.BrowserArguments(Env((GpuAccel.EnvVar, "off")), "on"));
        Assert.Null(GpuAccel.BrowserArguments(Env(), "on"));
        Assert.Null(GpuAccel.BrowserArguments(Env(), null));
        Assert.Null(GpuAccel.BrowserArguments(Env((GpuAccel.EnvVar, "on")), "off"));
    }

    [Fact]
    public void GpuAccel_ToggleFlipsTheCurrentChoice()
    {
        Assert.True(GpuAccel.IsEnabled(""));
        Assert.True(GpuAccel.IsEnabled("on"));
        Assert.False(GpuAccel.IsEnabled("off"));
        Assert.Equal("off", GpuAccel.Toggled(""));
        Assert.Equal("off", GpuAccel.Toggled("on"));
        Assert.Equal("on", GpuAccel.Toggled("off"));
    }

    [Fact]
    public void GpuAccel_SavedChoiceKeepsTheOtherPrefKeys()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("gpuprefs");
            Assert.Null(Autostart.ReadGpuAccelPref());

            Autostart.WriteNotificationsPref(false);
            WindowOpacity.Persist(0.5);
            Autostart.WriteGpuAccelPref("off");

            Assert.Equal("off", Autostart.ReadGpuAccelPref());
            Assert.False(Autostart.ReadNotificationsPref());
            Assert.Equal("0.5", WindowOpacity.ReadPersisted());

            WindowOpacity.Persist(0.8);
            Autostart.WriteNotificationsPref(true);
            Assert.Equal("off", Autostart.ReadGpuAccelPref());
            Assert.Equal("0.8", WindowOpacity.ReadPersisted());
        }
    }

    [Theory]
    [InlineData(null, "1.0.22", false, false)]
    [InlineData("0", "1.0.22", false, false)]
    [InlineData("true", "1.0.22", false, false)]
    [InlineData("1", "1.0.22", false, true)]
    [InlineData(null, "1.0.22-dev", false, true)]
    [InlineData(null, "1.0.22-dev.4", false, true)]
    [InlineData("1", "1.0.22", true, false)]
    [InlineData(null, "1.0.22-dev", true, false)]
    public void DevToolsPolicy_IsOffUnlessADevBuildOrTheFlag_AndNeverInAStorePackage(
        string? flag, string version, bool packaged, bool want)
    {
        Assert.Equal(
            want,
            DevToolsPolicy.Allowed(k => k == DevToolsPolicy.EnvVar ? flag : null, version, packaged));
    }

    [Fact]
    public void DevToolsPolicy_ThisProcessIsOffInATestRun()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope(DevToolsPolicy.EnvVar);
            env.Set(DevToolsPolicy.EnvVar, null);
            Assert.Equal(AppInfo.Version.Contains("-dev"), DevToolsPolicy.AllowedNow());
        }
    }

    private static TrayMenuState State(
        bool? gpu = null, double? opacity = null, bool live = true, bool account = true) =>
        new("1.0.0", null, null, GpuAccelEnabled: gpu, WindowOpacity: opacity, OpacityLive: live, StoreLane: !account);

    private static List<TrayButton> Buttons(TrayMenuState state) =>
        Menus.BuildTrayMenu(state).OfType<TrayButton>().ToList();

    [Fact]
    public void TrayActionIds_ComeFromTheGeneratedContract()
    {
        Assert.Equal("gpu-accel-toggle", SsfwWire.Id(SsfwAction.GpuAccelToggle));
        Assert.Equal("window-opacity-100", SsfwWire.Id(SsfwAction.WindowOpacity100));
        Assert.Equal("window-opacity-35", SsfwWire.Id(SsfwAction.WindowOpacity35));
        foreach (var literal in new[]
                 {
                     "license", "account", "gpu-accel-toggle", "new-window", "close-window",
                     "minimize", "zoom", "toggle-devtools",
                 })
        {
            Assert.Contains(
                literal,
                Enum.GetValues<SsfwAction>().Select(SsfwWire.Id));
        }
    }

    [Fact]
    public void Tray_HasNoLicenseRow_AndNoAccountRow_InAnyLane()
    {
        foreach (var account in new[] { true, false })
        {
            var buttons = Buttons(State(account: account));
            Assert.DoesNotContain(buttons, b => b.Action == "license");
            Assert.DoesNotContain(buttons, b => b.Action == "account");
            Assert.DoesNotContain(buttons, b => b.Action == "delete-account");
        }
    }

    [Theory]
    [InlineData(true, "Disable GPU Acceleration (restart required)")]
    [InlineData(false, "Enable GPU Acceleration (restart required)")]
    public void Tray_GpuRow_NamesTheNextState(bool enabled, string label)
    {
        var row = Assert.Single(Buttons(State(gpu: enabled)), b => b.Action == "gpu-accel-toggle");
        Assert.Equal(label, row.Label);
        Assert.DoesNotContain(Buttons(State()), b => b.Action == "gpu-accel-toggle");
    }

    [Fact]
    public void Tray_OpacityRows_HaveTheLinuxValues_AndMarkTheActivePreset()
    {
        Assert.Equal(
            new[] { 1.0, 0.8, 0.65, 0.5, 0.35 },
            Menus.OpacityPresets.Select(p => p.Value).ToArray());
        Assert.Equal(
            new[] { 100, 80, 65, 50, 35 },
            Menus.OpacityPresets.Select(p => p.Percent).ToArray());

        var rows = Buttons(State(opacity: 0.65)).Where(b => b.Action?.StartsWith("window-opacity-") == true).ToList();
        Assert.Equal(
            new[]
            {
                "Window opacity 100%", "Window opacity 80%", "* Window opacity 65%",
                "Window opacity 50%", "Window opacity 35%",
            },
            rows.Select(r => r.Label).ToArray());

        Assert.DoesNotContain(Buttons(State()), b => b.Action?.StartsWith("window-opacity-") == true);
    }

    [Fact]
    public void Tray_OpacityRows_SayWhenAPresetNeedsARestart()
    {
        var rows = Buttons(State(opacity: 1.0, live: false)).Where(b => b.Action?.StartsWith("window-opacity-") == true).ToList();
        Assert.All(rows, r => Assert.EndsWith("(restart required)", r.Label));
        Assert.Equal("* Window opacity 100% (restart required)", rows[0].Label);
    }

    [Fact]
    public void Tray_OpacityPresetActions_MapToTheirValue()
    {
        foreach (var preset in Menus.OpacityPresets)
        {
            Assert.Equal(preset.Value, Menus.OpacityForAction(preset.Action));
        }

        Assert.Null(Menus.OpacityForAction("open"));
        Assert.Null(Menus.OpacityForAction(null));
    }

    [Fact]
    public void Tray_DisplayGroup_HasOneDividerBeforeIt_AndOneAfter()
    {
        foreach (var state in new[] { State(gpu: true, opacity: 0.5), State(opacity: 0.5), State(gpu: false) })
        {
            var items = Menus.BuildTrayMenu(state);
            for (var i = 1; i < items.Count; i++)
            {
                Assert.False(items[i] is TrayDivider && items[i - 1] is TrayDivider, "two dividers in a row");
            }
        }
    }

    [Fact]
    public void Tray_RichestMenu_IsAsciiOnly_AndEveryActionIsKnown()
    {
        var richest = new TrayMenuState(
            "1.0.0", new UpdateInfo("2.0.0"), true,
            new ProtectionStatus(Present: true, Enabled: true, Status: "protected", ProtectedFileCount: 3),
            new SsgUpdateInfo("9.9.9"),
            new MemoryProtectionStatus(Present: true, Enabled: true, Status: "attention", DriftOpenCount: 1),
            2, true, 0.8, false, true);
        foreach (var button in Buttons(richest))
        {
            Assert.All(button.Label, c => Assert.True(c < 128, $"non-ASCII char in '{button.Label}'"));
            if (button.Action is not null)
            {
                Assert.Contains(button.Action, Menus.KnownActions);
            }
        }
    }

    [Fact]
    public void AppMenu_HasTheActionsOfTheMacAndLinuxMenuBar()
    {
        var groups = AppMenu.Build(devtoolsAllowed: false);
        Assert.Equal(
            new[] { "SigmaShake Desktop", "File", "View", "Window", "Help" },
            groups.Select(g => g.Title).ToArray());

        var actions = groups.SelectMany(g => g.Entries).Where(e => !e.IsSeparator).Select(e => e.Action!).ToList();
        foreach (var action in new[] { "new-window", "close-window", "minimize", "zoom" })
        {
            Assert.Contains(action, actions);
        }

        Assert.Contains("about", actions);
        Assert.Contains("quit", actions);
        Assert.Contains("reload", actions);
        Assert.Contains("docs", actions);
        Assert.Contains("privacy", actions);
        Assert.DoesNotContain("toggle-devtools", actions);
        var ids = Enum.GetValues<SsfwAction>().Select(SsfwWire.Id).ToHashSet();
        Assert.All(actions, a => Assert.Contains(a, ids));
    }

    [Fact]
    public void AppMenu_OffersTheInspectorOnlyWhenThePolicyAllowsIt()
    {
        var off = AppMenu.Build(false).Single(g => g.Title == "View").Entries;
        var on = AppMenu.Build(true).Single(g => g.Title == "View").Entries;

        Assert.DoesNotContain(off, e => e.Action == "toggle-devtools");
        Assert.Contains(on, e => e.Action == "toggle-devtools" && e.Label == "Toggle Developer Tools");
        Assert.Contains(on, e => e.IsSeparator);
    }

    [Fact]
    public void AppMenu_LabelsAreAscii_AndHaveNoMnemonicMark()
    {
        foreach (var entry in AppMenu.Build(true).SelectMany(g => g.Entries).Where(e => !e.IsSeparator))
        {
            Assert.All(entry.Label, c => Assert.True(c < 128));
            Assert.DoesNotContain('&', entry.Label);
        }
    }

    [Theory]
    [InlineData(FormWindowState.Normal, FormWindowState.Maximized)]
    [InlineData(FormWindowState.Maximized, FormWindowState.Normal)]
    [InlineData(FormWindowState.Minimized, FormWindowState.Maximized)]
    public void AppMenu_ZoomTogglesMaximized(FormWindowState from, FormWindowState to) =>
        Assert.Equal(to, AppMenu.Zoomed(from));

    [Fact]
    public void AppMenu_Create_BuildsTheStrip_AndAClickRunsTheAction()
    {
        RunSta(() =>
        {
            var clicked = new List<string?>();
            using var strip = AppMenu.Create(AppMenu.Build(true), clicked.Add);

            Assert.Equal(DockStyle.Top, strip.Dock);
            Assert.Equal(5, strip.Items.Count);
            var file = (ToolStripMenuItem)strip.Items[1];
            Assert.Equal("File", file.Text);
            ((ToolStripMenuItem)file.DropDownItems[0]).PerformClick();
            ((ToolStripMenuItem)file.DropDownItems[1]).PerformClick();
            Assert.Equal(new[] { "new-window", "close-window" }, clicked.ToArray());

            var app = (ToolStripMenuItem)strip.Items[0];
            Assert.IsType<ToolStripSeparator>(app.DropDownItems[1]);
        });
    }

    private sealed class FakeToastBackend : IToastBackend
    {
        public ToastResult Result = ToastResult.Shown;
        public bool Throw;
        public readonly List<string> Xml = new();
        public Action? Click;

        public ToastResult Show(string toastXml, Action activated)
        {
            if (Throw) throw new InvalidOperationException("no toast");
            Xml.Add(toastXml);
            Click = activated;
            return Result;
        }
    }

    private static void WithBackend(FakeToastBackend fake, Action body)
    {
        using (TestEnv.EnterGate())
        {
            var savedBackend = ToastNotifier.Backend;
            var savedSink = ToastNotifier.Activate;
            try
            {
                ToastNotifier.Backend = fake;
                body();
            }
            finally
            {
                ToastNotifier.Backend = savedBackend;
                ToastNotifier.Activate = savedSink;
            }
        }
    }

    [Fact]
    public void ToastXml_EscapesTheTexts_AndIsWellFormed()
    {
        var xml = ToastNotifier.BuildXml("A <b> & \"c\"", "x'y </text><evil/> \u0001\u0007 line\nbreak");
        var doc = new XmlDocument();
        doc.LoadXml(xml);

        var texts = doc.GetElementsByTagName("text");
        Assert.Equal(2, texts.Count);
        Assert.Equal("A <b> & \"c\"", texts[0]!.InnerText);
        Assert.Equal("x'y </text><evil/>  line\nbreak", texts[1]!.InnerText);
        Assert.Equal("ToastGeneric", doc.SelectSingleNode("//binding")!.Attributes!["template"]!.Value);
        Assert.Equal("foreground", doc.DocumentElement!.Attributes!["activationType"]!.Value);
    }

    [Fact]
    public void ToastXml_BoundsTheTexts()
    {
        var doc = new XmlDocument();
        doc.LoadXml(ToastNotifier.BuildXml(new string('t', 500), new string('b', 5000)));
        var texts = doc.GetElementsByTagName("text");
        Assert.Equal(ToastNotifier.MaxTitleChars, texts[0]!.InnerText.Length);
        Assert.Equal(ToastNotifier.MaxBodyChars, texts[1]!.InnerText.Length);
        Assert.Equal("", ToastNotifier.Clean("\u0001\u0002", 10));
    }

    [Theory]
    [InlineData(NotificationSetting.Enabled, "Shown")]
    [InlineData(NotificationSetting.DisabledByManifest, "Failed")]
    [InlineData(NotificationSetting.DisabledForUser, "Suppressed")]
    [InlineData(NotificationSetting.DisabledForApplication, "Suppressed")]
    [InlineData(NotificationSetting.DisabledByGroupPolicy, "Suppressed")]
    public void Toast_Decide_RespectsTheSettingsOfTheMachine(NotificationSetting setting, string want) =>
        Assert.Equal(want, ToastNotifier.Decide(setting).ToString());

    [Fact]
    public void Toast_Click_RunsTheActionOrTheDefaultOpen()
    {
        var fake = new FakeToastBackend();
        WithBackend(fake, () =>
        {
            var clicks = new List<string?>();
            ToastNotifier.Activate = clicks.Add;

            Assert.Equal(ToastResult.Shown, ToastNotifier.TryShow("t1", "b1", "config-guard"));
            fake.Click!();
            Assert.Equal(ToastResult.Shown, ToastNotifier.TryShow("t2", "b2", null));
            fake.Click!();
            Assert.Equal(ToastResult.Shown, ToastNotifier.TryShow("t3", "b3", ""));
            fake.Click!();

            Assert.Equal(new[] { "config-guard", "open", "open" }, clicks.ToArray());
            Assert.Equal(3, fake.Xml.Count);
        });
    }

    [Fact]
    public void Toast_ClickWithNoSink_DoesNothing()
    {
        var fake = new FakeToastBackend();
        WithBackend(fake, () =>
        {
            ToastNotifier.Activate = null;
            ToastNotifier.TryShow("t", "b", "open");
            fake.Click!();
        });
    }

    [Fact]
    public void Toast_BackendThrowing_FallsBackToTheBalloon()
    {
        WithBackend(new FakeToastBackend { Throw = true }, () =>
            Assert.Equal(ToastResult.Failed, ToastNotifier.TryShow("t", "b", null)));
        WithBackend(new FakeToastBackend { Result = ToastResult.Failed }, () =>
            Assert.Equal(ToastResult.Failed, ToastNotifier.TryShow("t", "b", null)));
        WithBackend(new FakeToastBackend { Result = ToastResult.Suppressed }, () =>
            Assert.Equal(ToastResult.Suppressed, ToastNotifier.TryShow("t", "b", null)));
    }

    [Fact]
    public void Toasts_ShowNotification_UsesTheToastFirst_ThenTheBalloon()
    {
        var shown = new FakeToastBackend();
        WithBackend(shown, () =>
        {
            using var home = new TempHomeScope("toastpref");
            RunSta(() =>
            {
                var title = "toast-" + Guid.NewGuid().ToString("N");
                Toasts.ShowNotification(title, "body");
                Assert.Contains(shown.Xml, x => x.Contains(title));
            });
        });
    }

    [Fact]
    public void TrayController_ShowBalloon_GoesThroughTheToast_AndTheClickDispatches()
    {
        var fake = new FakeToastBackend();
        WithBackend(fake, () =>
        {
            using var home = new TempHomeScope("trayToast");
            RunSta(() =>
            {
                var actions = new List<string?>();
                var tray = new TrayController(actions.Add);
                try
                {
                    var title = "tray-" + Guid.NewGuid().ToString("N");
                    tray.ShowBalloon(title, "body", clickAction: "memory-guard");
                    Assert.Contains(fake.Xml, x => x.Contains(title));
                    fake.Click!();
                    Assert.Equal(new[] { "memory-guard" }, actions.ToArray());

                    fake.Result = ToastResult.Failed;
                    tray.ShowBalloon("fallback", "body");
                }
                finally
                {
                    tray.Dispose();
                }
            });
        });
    }

    [Fact]
    public void ToastIdentity_RegistersTheNameUnderHkcuOnce()
    {
        lock (TestEnv.EnvGate)
        {
            var relPath = $@"Software\SigmaShakeDesktopTests\{Guid.NewGuid():N}";
            var baseKey = Registry.CurrentUser.CreateSubKey(relPath, writable: true);
            var saved = RegistryHive.CurrentUser;
            try
            {
                RegistryHive.CurrentUser = () => baseKey;
                ToastIdentity.ResetForTests();
                Assert.True(ToastIdentity.EnsureRegistered(@"C:\app\assets\icon.ico"));

                using (var key = baseKey.OpenSubKey(ToastIdentity.KeyPath))
                {
                    Assert.NotNull(key);
                    Assert.Equal("SigmaShake Desktop", key!.GetValue("DisplayName"));
                    Assert.Equal(@"C:\app\assets\icon.ico", key.GetValue("IconUri"));
                }

                RegistryHive.CurrentUser = () => throw new InvalidOperationException("must not open the registry");
                Assert.True(ToastIdentity.EnsureRegistered());

                RegistryHive.CurrentUser = () => baseKey;
                ToastIdentity.ResetForTests();
                Assert.True(ToastIdentity.EnsureRegistered(@"C:\app\assets\icon.ico"));
                ToastIdentity.ResetForTests();
                Assert.True(ToastIdentity.EnsureRegistered(null));
            }
            finally
            {
                ToastIdentity.ResetForTests();
                RegistryHive.CurrentUser = saved;
                baseKey.Dispose();
                try { Registry.CurrentUser.DeleteSubKeyTree(relPath, throwOnMissingSubKey: false); } catch { }
            }
        }
    }

    [Fact]
    public void ToastIdentity_RegistryFailure_ReturnsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            var saved = RegistryHive.CurrentUser;
            try
            {
                ToastIdentity.ResetForTests();
                RegistryHive.CurrentUser = () => throw new InvalidOperationException("no hive");
                Assert.False(ToastIdentity.EnsureRegistered());
            }
            finally
            {
                ToastIdentity.ResetForTests();
                RegistryHive.CurrentUser = saved;
            }
        }
    }

    private sealed class FakeOverlay : ITaskbarOverlay
    {
        public readonly List<(IntPtr Hwnd, IntPtr Icon, string Description)> Calls = new();
        public bool Throw;

        public void Set(IntPtr hwnd, IntPtr icon, string description)
        {
            if (Throw) throw new InvalidOperationException("no taskbar");
            Calls.Add((hwnd, icon, description));
        }
    }

    private static void WithOverlay(ITaskbarOverlay overlay, Action body)
    {
        using (TestEnv.EnterGate())
        {
            var saved = TaskbarBadge.Overlay;
            try
            {
                TaskbarBadge.Overlay = overlay;
                body();
            }
            finally
            {
                TaskbarBadge.Overlay = saved;
            }
        }
    }

    [Theory]
    [InlineData(1, "1")]
    [InlineData(9, "9")]
    [InlineData(10, "9+")]
    [InlineData(250, "9+")]
    [InlineData(0, "0")]
    [InlineData(-3, "0")]
    public void TaskbarBadge_Text(int count, string want) => Assert.Equal(want, TaskbarBadge.Text(count));

    [Fact]
    public void TaskbarBadge_Description_NamesTheCount()
    {
        Assert.Equal("1 pending approval", TaskbarBadge.Description(1));
        Assert.Equal("4 pending approvals", TaskbarBadge.Description(4));
    }

    [Fact]
    public void TaskbarBadge_Apply_SetsAndClearsTheOverlay()
    {
        var fake = new FakeOverlay();
        WithOverlay(fake, () =>
        {
            var hwnd = new IntPtr(0x1234);
            Assert.True(TaskbarBadge.Apply(hwnd, 3));
            Assert.True(TaskbarBadge.Apply(hwnd, 0));
            Assert.True(TaskbarBadge.Apply(hwnd, -1));

            Assert.Equal(3, fake.Calls.Count);
            Assert.Equal(hwnd, fake.Calls[0].Hwnd);
            Assert.NotEqual(IntPtr.Zero, fake.Calls[0].Icon);
            Assert.Equal("3 pending approvals", fake.Calls[0].Description);
            Assert.Equal(IntPtr.Zero, fake.Calls[1].Icon);
            Assert.Equal("", fake.Calls[1].Description);
            Assert.Equal(IntPtr.Zero, fake.Calls[2].Icon);
        });
    }

    [Fact]
    public void TaskbarBadge_Apply_FailsSoft()
    {
        var fake = new FakeOverlay();
        WithOverlay(fake, () =>
        {
            Assert.False(TaskbarBadge.Apply(IntPtr.Zero, 2));
            Assert.Empty(fake.Calls);

            fake.Throw = true;
            Assert.False(TaskbarBadge.Apply(new IntPtr(1), 2));
            Assert.False(TaskbarBadge.Apply(new IntPtr(1), 0));
        });
    }

    [Fact]
    public void TaskbarBadge_BuildIcon_Is16Pixels_ForOneAndForManyDigits()
    {
        foreach (var count in new[] { 1, 9, 12 })
        {
            using var icon = TaskbarBadge.BuildIcon(count);
            Assert.Equal(16, icon.Width);
            Assert.Equal(16, icon.Height);
            Assert.NotEqual(IntPtr.Zero, icon.Handle);
        }
    }

    [Fact]
    public void TaskbarBadge_RealShell_NeverThrows_ForAWindowThatDoesNotExist()
    {
        RunSta(() =>
        {
            lock (TestEnv.EnvGate)
            {
                Assert.False(TaskbarBadge.Apply(new IntPtr(0x7FFF0), 2));
                Assert.False(TaskbarBadge.Apply(new IntPtr(0x7FFF0), 0));
            }
        });
    }

    [Theory]
    [InlineData("report.pdf", "report.pdf")]
    [InlineData(@"C:\Users\a\evil.txt", "evil.txt")]
    [InlineData("../../etc/passwd", "passwd")]
    [InlineData("a<b>c:d\"e|f?g*.txt", "abcdefg.txt")]
    [InlineData("  spaced name.csv  ", "spaced name.csv")]
    [InlineData("trailing.dots...", "trailing.dots")]
    [InlineData("tab\tname\u0001.txt", "tabname.txt")]
    [InlineData("", "download")]
    [InlineData(null, "download")]
    [InlineData("...", "download")]
    [InlineData("dir/", "download")]
    [InlineData("CON", "_CON")]
    [InlineData("nul.txt", "_nul.txt")]
    [InlineData("Com3.tar.gz", "_Com3.tar.gz")]
    [InlineData("lpt9", "_lpt9")]
    [InlineData("console.txt", "console.txt")]
    [InlineData(".hidden", ".hidden")]
    public void SaveFileName_Sanitize(string? suggested, string want) =>
        Assert.Equal(want, SaveFileName.Sanitize(suggested));

    [Fact]
    public void SaveFileName_Sanitize_BoundsTheLength_AndKeepsAValidName()
    {
        var name = SaveFileName.Sanitize(new string('a', 400) + ".txt");
        Assert.Equal(SaveFileName.MaxChars, name.Length);
        Assert.DoesNotContain(name, c => Path.GetInvalidFileNameChars().Contains(c));
    }

    private const string DashboardOrigin = "http://127.0.0.1:5599/";

    private static void WithLivePort(int port, Action body)
    {
        using (TestEnv.EnterGate())
        {
            var previous = LiveDashboardPort.Current;
            try
            {
                LiveDashboardPort.Set(port);
                body();
            }
            finally
            {
                if (previous is { } p) LiveDashboardPort.Set(p); else LiveDashboardPort.Clear();
            }
        }
    }

    private static T Wait<T>(Task<T> task) => task.GetAwaiter().GetResult();

    private static bool OpacitySupportedOnWin =>
        SsfwAcl.SupportFor(SsfwMethod.SetWindowOpacity, SsfwOs.Win, SsfwLane.Direct) is null;

    private static JsonElement ParseElement(string json) => JsonDocument.Parse(json).RootElement.Clone();

    [Theory]
    [InlineData("http://127.0.0.1:5599/", true)]
    [InlineData("http://localhost:5599/plugins", true)]
    [InlineData("HTTP://127.0.0.1:5599/x?token=a", true)]
    [InlineData("http://127.0.0.1:5600/", false)]
    [InlineData("http://127.0.0.1/", false)]
    [InlineData("https://127.0.0.1:5599/", false)]
    [InlineData("http://127.0.0.1.evil.example:5599/", false)]
    [InlineData("http://evil.example:5599/", false)]
    [InlineData("not a url", false)]
    [InlineData(null, false)]
    public void DashboardBridge_OriginGate_NeedsTheExactLivePort(string? source, bool want)
    {
        WithLivePort(5599, () => Assert.Equal(want, DashboardBridge.IsAllowedDashboardOrigin(source)));
    }

    [Fact]
    public void DashboardBridge_OriginGate_FailsClosedWhenThePortIsUnknown()
    {
        lock (TestEnv.EnvGate)
        {
            var previous = LiveDashboardPort.Current;
            try
            {
                LiveDashboardPort.Clear();
                Assert.False(DashboardBridge.IsAllowedDashboardOrigin(DashboardOrigin));
            }
            finally
            {
                if (previous is { } p) LiveDashboardPort.Set(p);
            }
        }
    }

    [Theory]
    [InlineData("{\"v\":1,\"id\":\"a\",\"method\":\"x\",\"params\":{}}", true)]
    [InlineData("{\"v\":1,\"id\":\"a\"}", true)]
    [InlineData("{\"method\":\"purchasePro\"}", false)]
    [InlineData("{\"v\":\"1\",\"id\":\"a\"}", false)]
    [InlineData("{\"v\":1,\"id\":7}", false)]
    [InlineData("[1,2]", false)]
    [InlineData("\"text\"", false)]
    [InlineData("not json", false)]
    [InlineData("", false)]
    public void DashboardBridge_LooksLikeRequest(string text, bool want) =>
        Assert.Equal(want, DashboardBridge.LooksLikeRequest(text));

    [Fact]
    public void DashboardBridge_Handler_ClampsAndReportsTheResult()
    {
        var applied = new List<double>();
        var bridge = new DashboardBridge(v => { applied.Add(v); return true; });
        var host = new SsfwHost(bridge.Lookup);

        var ok = Wait(host.SetWindowOpacityAsync(new SetWindowOpacityParams(0.4), CancellationToken.None));
        Assert.True(ok.Ok);
        Assert.Equal(0.4, ok.Opacity);

        var clamped = Wait(host.SetWindowOpacityAsync(new SetWindowOpacityParams(7), CancellationToken.None));
        Assert.Equal(1.0, clamped.Opacity);
        Assert.Equal(new[] { 0.4, 1.0 }, applied.ToArray());

        Assert.Null(bridge.Lookup("getWizardState"));
        Assert.NotNull(bridge.Lookup("setWindowOpacity"));
    }

    [Fact]
    public void DashboardBridge_Handler_ReportsAWindowThatCouldNotApply()
    {
        var bridge = new DashboardBridge(_ => false);
        var result = Wait(new SsfwHost(bridge.Lookup).SetWindowOpacityAsync(new SetWindowOpacityParams(0.5), CancellationToken.None));
        Assert.False(result.Ok);
        Assert.Equal(0.5, result.Opacity);
    }

    [Fact]
    public void DashboardBridge_V1Request_GoesThroughTheDispatcher_AndTheReplyIsReturned()
    {
        WithLivePort(5599, () =>
        {
            var applied = new List<double>();
            var bridge = new DashboardBridge(v => { applied.Add(v); return true; });
            var request = "{\"v\":1,\"id\":\"op-1\",\"method\":\"setWindowOpacity\",\"params\":{\"opacity\":0.5}}";

            var reply = Wait(bridge.HandleAsync(DashboardOrigin, request));
            Assert.NotNull(reply);
            var root = ParseElement(reply!);
            Assert.Equal("op-1", root.GetProperty("id").GetString());

            if (OpacitySupportedOnWin)
            {
                Assert.True(root.GetProperty("ok").GetBoolean(), reply);
                Assert.Equal(0.5, root.GetProperty("result").GetProperty("opacity").GetDouble());
                Assert.True(root.GetProperty("result").GetProperty("ok").GetBoolean());
                Assert.Equal(new[] { 0.5 }, applied.ToArray());
            }
            else
            {
                Assert.False(root.GetProperty("ok").GetBoolean(), reply);
                Assert.Equal("unsupported_os", root.GetProperty("error").GetProperty("code").GetString());
                Assert.Empty(applied);
            }
        });
    }

    [Fact]
    public void DashboardBridge_V1Request_WithOutOfRangeOpacity_IsRefusedByTheValidator()
    {
        WithLivePort(5599, () =>
        {
            var applied = new List<double>();
            var bridge = new DashboardBridge(v => { applied.Add(v); return true; });
            var reply = Wait(bridge.HandleAsync(
                DashboardOrigin,
                "{\"v\":1,\"id\":\"op-2\",\"method\":\"setWindowOpacity\",\"params\":{\"opacity\":3}}"));

            Assert.False(ParseElement(reply!).GetProperty("ok").GetBoolean());
            Assert.Empty(applied);
        });
    }

    [Fact]
    public void DashboardBridge_DropsAMessageFromAForeignOrigin_AndOtherStringMessages()
    {
        WithLivePort(5599, () =>
        {
            var applied = new List<double>();
            var bridge = new DashboardBridge(v => { applied.Add(v); return true; });
            var request = "{\"v\":1,\"id\":\"x\",\"method\":\"setWindowOpacity\",\"params\":{\"opacity\":0.5}}";

            Assert.Null(Wait(bridge.HandleAsync("https://evil.example/", request)));
            Assert.Null(Wait(bridge.HandleAsync("http://127.0.0.1:9/", request)));
            Assert.Null(Wait(bridge.HandleAsync(DashboardOrigin, "{\"method\":\"purchasePro\"}")));
            Assert.Null(Wait(bridge.HandleAsync(DashboardOrigin, "{\"method\":\"setWindowOpacity\",\"params\":{\"opacity\":0.5}}")));
            Assert.Null(Wait(bridge.HandleAsync(DashboardOrigin, null)));
            Assert.Empty(applied);
        });
    }

    [Fact]
    public void DashboardBridge_DropsAnOversizedMessage_AndOverTheRateCap()
    {
        var huge = "{\"v\":1,\"id\":\"x\",\"pad\":\"" + new string('a', RpcLimits.MaxSsfwMessageChars) + "\"}";
        WithLivePort(5599, () =>
        {
            var applied = new List<double>();
            long now = 0;
            var limiter = new RpcRateLimiter(1, 0.0001, () => now);
            var bridge = new DashboardBridge(v => { applied.Add(v); return true; }, limiter: limiter);

            Assert.Null(Wait(bridge.HandleAsync(DashboardOrigin, huge)));

            var request = "{\"v\":1,\"id\":\"r1\",\"method\":\"setWindowOpacity\",\"params\":{\"opacity\":0.5}}";
            Assert.NotNull(Wait(bridge.HandleAsync(DashboardOrigin, request)));
            Assert.Null(Wait(bridge.HandleAsync(DashboardOrigin, request)));
            Assert.True(applied.Count <= 1);
        });
    }

    [Fact]
    public void DashboardBridge_SaveBlobDownload_Accepts16MiBOfBase64_AndRefusesMore()
    {
        string Request(int chars) =>
            "{\"v\":1,\"id\":\"b1\",\"method\":\"saveBlobDownload\",\"params\":{\"filename\":\"a.bin\",\"contentB64\":\"" + new string('A', chars) + "\"}}";

        var exact = Request(16_777_216);
        var plusOne = Request(16_777_217);
        var aboveCap = Request(RpcLimits.MaxSsfwMessageChars);

        WithLivePort(5599, () =>
        {
            var written = new List<int>();
            var blob = new BlobDownload(_ => (true, "C:\\x\\a.bin", null), (_, data) => written.Add(data.Length));
            var bridge = new DashboardBridge(_ => true, blob: blob);

            var ok = ParseElement(Wait(bridge.HandleAsync(DashboardOrigin, exact))!);
            Assert.True(ok.GetProperty("ok").GetBoolean());
            Assert.Equal("C:\\x\\a.bin", ok.GetProperty("result").GetProperty("path").GetString());
            Assert.Equal(new[] { 12_582_912 }, written);

            var over = ParseElement(Wait(bridge.HandleAsync(DashboardOrigin, plusOne))!);
            Assert.False(over.GetProperty("ok").GetBoolean());
            Assert.Equal("invalid_params", over.GetProperty("error").GetProperty("code").GetString());
            Assert.Single(written);

            Assert.Null(Wait(bridge.HandleAsync(DashboardOrigin, aboveCap)));
            Assert.Single(written);
        });
    }

    [Fact]
    public void WindowOpacity_PersistedValueCarriesTheSavedPreset()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("opacitypreset");
            foreach (var preset in Menus.OpacityPresets)
            {
                WindowOpacity.Persist(preset.Value);
                Assert.True(WindowOpacity.TryParse(WindowOpacity.ReadPersisted(), out var back));
                Assert.Equal(preset.Value, back);
            }
        }
    }
}
