using System;
using System.IO;
using System.Text.Json;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Ui;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class FinalResidualsTests
{
    private static void RunSta(Action body)
    {
        Exception? ex = null;
        var t = new System.Threading.Thread(() =>
        {
            try { body(); }
            catch (Exception e) { ex = e; }
        });
        t.SetApartmentState(System.Threading.ApartmentState.STA);
        t.IsBackground = true;
        t.Start();
        t.Join(System.TimeSpan.FromSeconds(20));
        if (ex != null) throw ex;
    }

    [Fact]
    public void TrayController_LoadsTrayIconFromDisk_WhenAssetPresent()
    {
        lock (TestEnv.EnvGate)
        {
            var assetsDir = Path.Combine(AppContext.BaseDirectory, "assets");
            var icoPath = Path.Combine(assetsDir, "tray-icon.ico");
            bool createdDir = !Directory.Exists(assetsDir);
            if (File.Exists(icoPath)) return;

            RunSta(() =>
            {
                try
                {
                    Directory.CreateDirectory(assetsDir);
                    using (var fs = File.Create(icoPath))
                    {
                        SystemIcons.Application.Save(fs);
                    }
                    Assert.True(File.Exists(icoPath));

                    var tray = new TrayController(_ => { });
                    try
                    {
                        var field = typeof(TrayController).GetField(
                            "_notifyIcon",
                            System.Reflection.BindingFlags.NonPublic | System.Reflection.BindingFlags.Instance);
                        Assert.NotNull(field);
                        var notifyIcon = (NotifyIcon)field!.GetValue(tray)!;
                        Assert.NotNull(notifyIcon.Icon);
                    }
                    finally
                    {
                        tray.Dispose();
                    }
                }
                finally
                {
                    try { if (File.Exists(icoPath)) File.Delete(icoPath); } catch { }
                    try { if (createdDir && Directory.Exists(assetsDir)) Directory.Delete(assetsDir); }
                    catch { }
                }
            });
        }
    }

    [Fact]
    public void UpdateState_MarkNotified_ReplaceFails_DirectWriteSucceeds_ValueLands()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("fr-update-fallback-ok");
            var path = home.Path("desktop-update-state.json");

            UpdateState.MarkNotified("hash-prior", "0.1.0");
            Assert.True(File.Exists(path));

            using (HoldFileOpen(path, FileShare.ReadWrite))
            {
                var ex = Record.Exception(() => UpdateState.MarkNotified("hash-fallback", "0.2.0"));
                Assert.Null(ex);
            }

            Assert.True(UpdateState.AlreadyNotified("hash-fallback"));
            Assert.False(UpdateState.AlreadyNotified("hash-prior"));
            using var doc = JsonDocument.Parse(File.ReadAllText(path));
            Assert.Equal("hash-fallback", doc.RootElement.GetProperty("notifiedHash").GetString());
            Assert.Equal("0.2.0", doc.RootElement.GetProperty("notifiedVersion").GetString());

            Assert.Empty(Directory.GetFiles(home.HomeDir, "desktop-update-state.json.*.tmp"));
        }
    }

    [Fact]
    public void WizardState_Save_ReplaceFails_DirectWriteSucceeds_ValuePersists()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("fr-wizard-fallback-ok");
            var path = home.Path("wizard.json");

            WizardState.Save(s => s.Profile = "seed");
            Assert.True(File.Exists(path));

            WizardStateData merged;
            using (HoldFileOpen(path, FileShare.ReadWrite))
            {
                merged = WizardState.Save(s => s.SetupCompleted = true);
            }

            Assert.Equal("seed", merged.Profile);
            Assert.True(merged.SetupCompleted);

            var reloaded = WizardState.Load();
            Assert.Equal("seed", reloaded.Profile);
            Assert.True(reloaded.SetupCompleted);
            Assert.True(WizardState.IsComplete());

            Assert.Empty(Directory.GetFiles(home.HomeDir, "wizard.json.*.tmp"));
        }
    }

    private static FileStream HoldFileOpen(string path, FileShare share) =>
        new(path, FileMode.Open, FileAccess.Read, share);
}
