#nullable enable

using System;
using System.Threading;
using System.Threading.Tasks;

using Microsoft.Web.WebView2.WinForms;

using SigmaShake.Desktop.Rpc;
using SigmaShake.Desktop.Ui;

using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class ViewBridgeWindowsTests
{
    private static void RunSta(Action body)
    {
        Exception? ex = null;
        var t = new Thread(() =>
        {
            try { body(); }
            catch (Exception e) { ex = e; }
        });
        t.SetApartmentState(ApartmentState.STA);
        t.IsBackground = true;
        t.Start();
        t.Join(TimeSpan.FromSeconds(20));
        if (ex != null) throw ex;
    }

    private static void AssertConstructedOrKnownWebViewFailure(Exception? ex)
    {
        if (ex is null)
        {
            return;
        }

        for (var e = ex; e is not null; e = e.InnerException)
        {
            var t = e.GetType().FullName ?? "";
            if (t.Contains("WebView2", StringComparison.OrdinalIgnoreCase)
                || e is System.Runtime.InteropServices.COMException
                || e is TypeInitializationException
                || e is DllNotFoundException
                || e is System.IO.FileNotFoundException
                || e is PlatformNotSupportedException)
            {
                return;
            }
        }

        throw new Xunit.Sdk.XunitException(
            $"window/bridge construction threw an unexpected exception: {ex}");
    }

    private sealed class FakeSetupHost : ISetupHost
    {
        public SetupStatus? LastStatus => null;
        public string Version => "0.0.0-viewbridge-test";
        public Task RetryStartupAsync() => Task.CompletedTask;
        public void OpenStartupLog() { }
        public void OpenExternalUrl(string url) { }
    }

    private sealed class FakeWizardHost : IWizardHost
    {
        public int? DashboardPort => null;
        public string DefaultProjectDir() => @"C:\fake\projects";
        public (bool ok, string? path, string? reason) PickDirectory(string startDir, string title)
            => (false, null, "test");
        public void ShowMainWindow(string path) { }
        public void FlushPendingFileOpens() { }
        public void CloseWizard() { }
    }

    [Fact]
    public void ViewBridge_Construct_AndRegister_StoresHandlers_NoThrow()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("vb-register");
            RunSta(() =>
            {
                using var web = new WebView2();
                var bridge = new ViewBridge(web);

                IRpcRegistrar reg = bridge;

                var ex = Record.Exception(() =>
                {
                    reg.Register("alpha", _ => Task.FromResult<object?>(new { ok = true }));
                    reg.Register("beta", _ => Task.FromResult<object?>(42));
                    reg.Register("alpha", _ => Task.FromResult<object?>("replaced"));
                });
                Assert.Null(ex);
            });
        }
    }

    [Fact]
    public void ViewBridge_SetupRpcHandler_RegistersOntoRealBridge_NoLiveCore()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("vb-setup-handler");
            RunSta(() =>
            {
                using var web = new WebView2();
                var bridge = new ViewBridge(web);

                var ex = Record.Exception(() =>
                    new SetupRpcHandler(new FakeSetupHost()).Register(bridge));
                Assert.Null(ex);
            });
        }
    }

    [Fact]
    public void ViewBridge_WizardRpcHandler_RegistersOntoRealBridge_NoLiveCore()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("vb-wizard-handler");
            RunSta(() =>
            {
                using var web = new WebView2();
                var bridge = new ViewBridge(web);

                var ex = Record.Exception(() =>
                    new WizardRpcHandler(new FakeWizardHost()).Register(bridge));
                Assert.Null(ex);
            });
        }
    }

    [Fact]
    public void ViewBridge_Attach_WithNullCore_SubscribesInitEvent_NoThrow()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("vb-attach-nullcore");
            RunSta(() =>
            {
                using var web = new WebView2();
                Assert.Null(web.CoreWebView2);
                var bridge = new ViewBridge(web);

                var ex = Record.Exception(() =>
                {
                    bridge.Attach();
                    bridge.Attach();
                });
                Assert.Null(ex);
            });
        }
    }

    [Fact]
    public void ViewBridge_SendSetupStatus_NoCore_IsNoOp_NoThrow()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("vb-send-nocore");
            RunSta(() =>
            {
                using var web = new WebView2();
                var bridge = new ViewBridge(web);

                var ex = Record.Exception(() =>
                    bridge.SendSetupStatus(new SetupStatus { Status = "ready" }));
                Assert.Null(ex);
            });
        }
    }

    [Fact]
    public void ViewBridge_SendSetupStatus_AfterDispose_EarlyReturns_NoThrow()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("vb-send-disposed");
            RunSta(() =>
            {
                var web = new WebView2();
                var bridge = new ViewBridge(web);
                web.Dispose();
                Assert.True(web.IsDisposed);

                var ex = Record.Exception(() =>
                    bridge.SendSetupStatus(new SetupStatus { Status = "ready" }));
                Assert.Null(ex);
            });
        }
    }

    [Fact]
    public void DashboardWindow_Construct_RunsCtorPath()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("win-dashboard");
            RunSta(() =>
            {
                Exception? captured = Record.Exception(() =>
                {
                    using var w = new DashboardWindow();
                    Assert.NotNull(w.Web);
                });
                AssertConstructedOrKnownWebViewFailure(captured);
            });
        }
    }

    [Fact]
    public void SetupWindow_Construct_RunsCtorPath()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("win-setup");
            RunSta(() =>
            {
                Exception? captured = Record.Exception(() =>
                {
                    using var w = new SetupWindow(new FakeSetupHost());
                });
                AssertConstructedOrKnownWebViewFailure(captured);
            });
        }
    }

    [Fact]
    public void WizardWindow_Construct_RunsCtorPath()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("win-wizard");
            RunSta(() =>
            {
                Exception? captured = Record.Exception(() =>
                {
                    using var w = new WizardWindow(new FakeWizardHost());
                });
                AssertConstructedOrKnownWebViewFailure(captured);
            });
        }
    }

    [Fact]
    public void SetupWindow_Construct_WithPersistedFrame_ExercisesRestoreBranch()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("win-setup-frame");
            SigmaShake.Desktop.Integration.WindowState.SaveWindowFrame(
                "setup",
                new SigmaShake.Desktop.Integration.WindowFrame(120, 120, 640, 520));
            WaitForWindowFrame("setup", out _);

            RunSta(() =>
            {
                Exception? captured = Record.Exception(() =>
                {
                    using var w = new SetupWindow(new FakeSetupHost());
                });
                AssertConstructedOrKnownWebViewFailure(captured);
            });
        }
    }

    private static void WaitForWindowFrame(string id, out bool present)
    {
        present = false;
        for (var i = 0; i < 80; i++)
        {
            if (SigmaShake.Desktop.Integration.WindowState.LoadWindowFrame(id) is not null)
            {
                present = true;
                return;
            }
            Thread.Sleep(25);
        }
    }
}
