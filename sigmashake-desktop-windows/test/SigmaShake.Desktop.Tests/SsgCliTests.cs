using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Net;
using System.Threading.Tasks;

using SigmaShake.Desktop.Models;
using SigmaShake.Desktop.Rpc;

using Ssfw;

using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class SsgCliTests
{

    private static string RealBinaryPath()
    {
        var comspec = Environment.GetEnvironmentVariable("ComSpec");
        if (!string.IsNullOrEmpty(comspec) && File.Exists(comspec))
            return comspec;
        return Path.Combine(Environment.SystemDirectory, "cmd.exe");
    }

    private static SsgCli.SplitCapture Cap(
        int? code, string stdout = "", string stderr = "", string? spawnError = null) =>
        new(code, stdout, stderr, spawnError);

    private const string ValidInitPlanJson =
        "{\"cwd\":\"C:\\\\proj\",\"files\":[],\"adapters\":[]," +
        "\"smartDetection\":{\"enabled\":false,\"rulesets\":[],\"summary\":\"\"}," +
        "\"autostart\":{\"enabled\":false,\"platform\":\"win32\",\"revert\":\"\"}," +
        "\"docs\":[],\"rollbackCommand\":\"ssg uninstall\"}";

    private static int GetFreeLoopbackPort()
    {
        var l = new System.Net.Sockets.TcpListener(IPAddress.Loopback, 0);
        l.Start();
        try { return ((IPEndPoint)l.LocalEndpoint).Port; }
        finally { l.Stop(); }
    }

    private static HttpListener StartHttpListener(int port, int statusCode)
    {
        var listener = new HttpListener();
        listener.Prefixes.Add($"http://127.0.0.1:{port}/");
        listener.Start();
        _ = Task.Run(async () =>
        {
            while (listener.IsListening)
            {
                HttpListenerContext ctx;
                try { ctx = await listener.GetContextAsync().ConfigureAwait(false); }
                catch { return; }
                try
                {
                    ctx.Response.StatusCode = statusCode;
                    ctx.Response.ContentLength64 = 0;
                    ctx.Response.OutputStream.Close();
                }
                catch { }
            }
        });
        return listener;
    }

    private static void StopHttpListener(HttpListener? listener)
    {
        if (listener is null) return;
        try { listener.Stop(); } catch { }
        try { listener.Close(); } catch { }
    }

    [Fact]
    public async Task BuildInitPlan_Ok_WhenExitZeroAndValidJson()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: ValidInitPlanJson));

                var r = await SsgCli.BuildInitPlanAsync("C:\\proj", null, false, false, false);

                Assert.True(r.Ok);
                Assert.NotNull(r.Plan);
                Assert.Equal("C:\\proj", r.Plan!.Cwd);
                Assert.Equal("ssg uninstall", r.Plan.RollbackCommand);
                Assert.Null(r.Error);
                Assert.Equal("ssg init --json --dry-run --no-autostart", r.EquivalentCommand);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task BuildInitPlan_PassesClientAndNoFlagsIntoEquivalentCommand()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());
                IReadOnlyList<string>? seenArgs = null;
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                {
                    seenArgs = args;
                    return Task.FromResult(Cap(0, stdout: ValidInitPlanJson));
                };

                var r = await SsgCli.BuildInitPlanAsync(
                    "C:\\proj", "claude-code", noSmart: true, noRules: true, noSelfProtection: true);

                Assert.True(r.Ok);
                Assert.Equal(
                    "ssg init --json --dry-run --no-autostart --no-smart --no-rules --no-self-protection --client=claude-code",
                    r.EquivalentCommand);
                Assert.NotNull(seenArgs);
                Assert.Contains("--client=claude-code", seenArgs!);
                Assert.Contains("--no-smart", seenArgs!);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Theory]
    [InlineData(false)]
    [InlineData(true)]
    public async Task BuildInitPlan_NoDevkit_MapsToFlag(bool noDevkit)
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());
                IReadOnlyList<string>? seenArgs = null;
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                {
                    seenArgs = args;
                    return Task.FromResult(Cap(0, stdout: ValidInitPlanJson));
                };

                var r = await SsgCli.BuildInitPlanAsync(
                    "C:\\proj", null, false, false, false, noDevkit: noDevkit);

                Assert.True(r.Ok);
                Assert.NotNull(seenArgs);
                Assert.Equal(noDevkit, seenArgs!.Contains("--no-devkit"));
                Assert.Equal(noDevkit, r.EquivalentCommand!.Contains("--no-devkit"));
                Assert.Equal("init", seenArgs![0]);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Theory]
    [InlineData(false)]
    [InlineData(true)]
    public async Task RunInstall_NoDevkit_MapsToFlag(bool noDevkit)
    {
        using var env = new EnvScope("SSG_BIN");
        var tempDir = TestEnv.NewTempDir("ssgcli-install");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());
                IReadOnlyList<string>? initArgs = null;
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                {
                    if (args.Count > 0 && args[0] == "init") initArgs = args;
                    return Task.FromResult(Cap(0, stdout: "installed"));
                };

                var r = await SsgCli.RunInstallAsync(
                    tempDir, null, false, false, false,
                    acceptTerms: true,
                    hubRulesets: Array.Empty<string>(),
                    removeDesktopShortcut: false,
                    startAtLogin: null,
                    dashboardPort: null,
                    setAutostart: null,
                    noDevkit: noDevkit);

                Assert.True(r.Ok);
                Assert.NotNull(initArgs);
                Assert.Equal(noDevkit, initArgs!.Contains("--no-devkit"));
                Assert.Equal(noDevkit, r.EquivalentCommand!.Contains("--no-devkit"));
            }
        }
        finally
        {
            SsgCli.CaptureSplitHook = null;
            TestEnv.TryDeleteDir(tempDir);
        }
    }

    [Fact]
    public async Task BuildInitPlan_Error_WhenStdoutInvalidJson()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: "{ not json "));

                var r = await SsgCli.BuildInitPlanAsync("C:\\proj", null, false, false, false);

                Assert.False(r.Ok);
                Assert.Null(r.Plan);
                Assert.NotNull(r.Error);
                Assert.Contains("Failed to parse ssg init JSON", r.Error!);
                Assert.Equal("ssg init --json --dry-run --no-autostart", r.EquivalentCommand);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task BuildInitPlan_Error_WhenJsonNullLiteral()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: "null"));

                var r = await SsgCli.BuildInitPlanAsync("C:\\proj", null, false, false, false);

                Assert.False(r.Ok);
                Assert.Null(r.Plan);
                Assert.Equal("Failed to parse ssg init JSON: null", r.Error);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task BuildInitPlan_Error_WhenNonZeroExit_UsesStderr()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(1, stderr: "boom: not a project\n"));

                var r = await SsgCli.BuildInitPlanAsync("C:\\proj", null, false, false, false);

                Assert.False(r.Ok);
                Assert.Null(r.Plan);
                Assert.Equal("boom: not a project", r.Error);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task BuildInitPlan_Error_NonZeroExit_BlankStderr_FallsBackToCode()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(3, stderr: "   "));

                var r = await SsgCli.BuildInitPlanAsync("C:\\proj", null, false, false, false);

                Assert.False(r.Ok);
                Assert.Equal("ssg exited 3", r.Error);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task BuildInitPlan_Error_WhenSpawnError()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(null, spawnError: "AV quarantined ssg.exe"));

                var r = await SsgCli.BuildInitPlanAsync("C:\\proj", null, false, false, false);

                Assert.False(r.Ok);
                Assert.Null(r.Plan);
                Assert.Equal("AV quarantined ssg.exe", r.Error);
                Assert.Equal("ssg init --json --dry-run --no-autostart", r.EquivalentCommand);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task RunInstall_Ok_HubGoodIdInstalled_AutostartEnabled()
    {
        using var env = new EnvScope("SSG_BIN");
        var tempDir = TestEnv.NewTempDir("ssgcli-install");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                var autostartCalled = false;
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                {
                    if (args.Count >= 2 && args[0] == "hub" && args[1] == "pull")
                        return Task.FromResult(Cap(0, stdout: $"pulled {args[2]}"));
                    return Task.FromResult(Cap(0, stdout: "installed"));
                };

                var r = await SsgCli.RunInstallAsync(
                    tempDir,
                    client: null,
                    noSmart: false,
                    noRules: false,
                    noSelfProtection: false,
                    acceptTerms: true,
                    hubRulesets: new[] { "good-id" },
                    removeDesktopShortcut: false,
                    startAtLogin: true,
                    dashboardPort: null,
                    setAutostart: enable => { autostartCalled = true; return ("m", "msg"); });

                Assert.True(r.Ok);
                Assert.Null(r.Error);
                Assert.NotNull(r.HubInstalled);
                Assert.Contains("good-id", r.HubInstalled!);
                Assert.Empty(r.HubFailed!);
                Assert.True(autostartCalled);
                Assert.NotNull(r.Log);
                Assert.Contains("installed", r.Log!);
                Assert.Contains("ssg hub pull good-id", r.Log!);
                Assert.Contains("autostart enable", r.Log!);
                Assert.Contains("m: msg", r.Log!);
            }
        }
        finally
        {
            SsgCli.CaptureSplitHook = null;
            TestEnv.TryDeleteDir(tempDir);
        }
    }

    [Fact]
    public async Task RunInstall_InvalidHubId_RejectedByRegex_NoShellOut()
    {
        using var env = new EnvScope("SSG_BIN");
        var tempDir = TestEnv.NewTempDir("ssgcli-install");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                var pullAttempted = false;
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                {
                    if (args.Count >= 2 && args[0] == "hub" && args[1] == "pull")
                        pullAttempted = true;
                    return Task.FromResult(Cap(0, stdout: "installed"));
                };

                var r = await SsgCli.RunInstallAsync(
                    tempDir, null, false, false, false,
                    acceptTerms: false,
                    hubRulesets: new[] { "BAD ID!" },
                    removeDesktopShortcut: false,
                    startAtLogin: null,
                    dashboardPort: null,
                    setAutostart: null);

                Assert.True(r.Ok);
                Assert.NotNull(r.HubFailed);
                Assert.Contains("BAD ID!", r.HubFailed!);
                Assert.Empty(r.HubInstalled!);
                Assert.False(pullAttempted);
            }
        }
        finally
        {
            SsgCli.CaptureSplitHook = null;
            TestEnv.TryDeleteDir(tempDir);
        }
    }

    [Fact]
    public async Task RunInstall_Error_WhenDirectoryDoesNotExist()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                var hookCalled = false;
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                {
                    hookCalled = true;
                    return Task.FromResult(Cap(0, stdout: "installed"));
                };

                var missing = Path.Combine(Path.GetTempPath(), "ssgcli-no-such-" + Guid.NewGuid().ToString("N"));
                var r = await SsgCli.RunInstallAsync(
                    missing, null, false, false, false, false,
                    Array.Empty<string>(), false, null, null, null);

                Assert.False(r.Ok);
                Assert.NotNull(r.Error);
                Assert.Contains("Directory does not exist", r.Error!);
                Assert.False(hookCalled);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task RunInstall_Error_WhenInitExitsNonZero()
    {
        using var env = new EnvScope("SSG_BIN");
        var tempDir = TestEnv.NewTempDir("ssgcli-install");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(1, stderr: "init failed: permission denied"));

                var r = await SsgCli.RunInstallAsync(
                    tempDir, null, false, false, false, false,
                    Array.Empty<string>(), false, null, null, null);

                Assert.False(r.Ok);
                Assert.NotNull(r.Error);
                Assert.Contains("init failed", r.Error!);
                Assert.Null(r.HubInstalled);
            }
        }
        finally
        {
            SsgCli.CaptureSplitHook = null;
            TestEnv.TryDeleteDir(tempDir);
        }
    }

    [Fact]
    public async Task RunInstall_Error_WhenInitSpawnFails()
    {
        using var env = new EnvScope("SSG_BIN");
        var tempDir = TestEnv.NewTempDir("ssgcli-install");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(null, spawnError: "EACCES spawning ssg"));

                var r = await SsgCli.RunInstallAsync(
                    tempDir, null, false, false, false, false,
                    Array.Empty<string>(), false, null, null, null);

                Assert.False(r.Ok);
                Assert.Equal("EACCES spawning ssg", r.Error);
            }
        }
        finally
        {
            SsgCli.CaptureSplitHook = null;
            TestEnv.TryDeleteDir(tempDir);
        }
    }

    [Fact]
    public async Task RunInstall_AutostartCallbackThrowing_IsCaughtAndLogged()
    {
        using var env = new EnvScope("SSG_BIN");
        var tempDir = TestEnv.NewTempDir("ssgcli-install");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: "installed"));

                var r = await SsgCli.RunInstallAsync(
                    tempDir, null, false, false, false, false,
                    Array.Empty<string>(),
                    removeDesktopShortcut: false,
                    startAtLogin: false,
                    dashboardPort: null,
                    setAutostart: _ => throw new InvalidOperationException("registry locked"));

                Assert.True(r.Ok);
                Assert.NotNull(r.Log);
                Assert.Contains("autostart disable", r.Log!);
                Assert.Contains("failed: registry locked", r.Log!);
            }
        }
        finally
        {
            SsgCli.CaptureSplitHook = null;
            TestEnv.TryDeleteDir(tempDir);
        }
    }

    [Fact]
    public async Task RunInstall_AcceptTermsTrue_AddsAcceptTermsFlag()
    {
        using var env = new EnvScope("SSG_BIN");
        var tempDir = TestEnv.NewTempDir("ssgcli-install");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                IReadOnlyList<string>? capturedArgs = null;
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                {
                    if (args.Count > 0 && args[0] == "init")
                        capturedArgs = args;
                    return Task.FromResult(Cap(0, stdout: "ok"));
                };

                var r = await SsgCli.RunInstallAsync(
                    tempDir, null, false, false, false, true,
                    Array.Empty<string>(), false, null, null, null);

                Assert.True(r.Ok);
                Assert.NotNull(capturedArgs);
                Assert.Contains("--accept-terms", capturedArgs!);
            }
        }
        finally
        {
            SsgCli.CaptureSplitHook = null;
            TestEnv.TryDeleteDir(tempDir);
        }
    }

    [Fact]
    public async Task RunInstall_AcceptTermsFalse_OmitsAcceptTermsFlag()
    {
        using var env = new EnvScope("SSG_BIN");
        var tempDir = TestEnv.NewTempDir("ssgcli-install");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                IReadOnlyList<string>? capturedArgs = null;
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                {
                    if (args.Count > 0 && args[0] == "init")
                        capturedArgs = args;
                    return Task.FromResult(Cap(0, stdout: "ok"));
                };

                var r = await SsgCli.RunInstallAsync(
                    tempDir, null, false, false, false, false,
                    Array.Empty<string>(), false, null, null, null);

                Assert.True(r.Ok);
                Assert.NotNull(capturedArgs);
                Assert.DoesNotContain("--accept-terms", capturedArgs!);
            }
        }
        finally
        {
            SsgCli.CaptureSplitHook = null;
            TestEnv.TryDeleteDir(tempDir);
        }
    }

    [Fact]
    public async Task ListHubRulesets_Ok_MapsRegistryItems()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                const string json =
                    "[{\"id\":\"react\",\"title\":\"React Rules\",\"author\":\"acme\"," +
                    "\"technologies\":[\"react\",\"ts\"],\"rule_count\":12,\"download_count\":345}," +
                    "{\"id\":\"bare\"}," +
                    "\"not-an-object\"," +
                    "{\"title\":\"no id\"}]";
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: json));

                var r = await SsgCli.ListHubRulesetsAsync("react");

                Assert.True(r.Ok);
                Assert.NotNull(r.Rulesets);
                Assert.Equal(2, r.Rulesets!.Count);

                var react = r.Rulesets[0];
                Assert.Equal("react", react.Id);
                Assert.Equal("React Rules", react.Title);
                Assert.Equal("acme", react.Author);
                Assert.Equal(new List<string> { "react", "ts" }, react.Technologies);
                Assert.Equal(12, react.RuleCount);
                Assert.Equal(345, react.DownloadCount);

                var bare = r.Rulesets[1];
                Assert.Equal("bare", bare.Id);
                Assert.Equal("bare", bare.Title);
                Assert.Equal("unknown", bare.Author);
                Assert.Empty(bare.Technologies);
                Assert.Equal(0, bare.RuleCount);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task ListHubRulesets_Ok_NonArrayRoot_ReturnsEmptyList()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: "{\"unexpected\":true}"));

                var r = await SsgCli.ListHubRulesetsAsync(null);

                Assert.True(r.Ok);
                Assert.NotNull(r.Rulesets);
                Assert.Empty(r.Rulesets!);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task ListHubRulesets_Error_OnBadJson()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: "[ broken"));

                var r = await SsgCli.ListHubRulesetsAsync(null);

                Assert.False(r.Ok);
                Assert.Null(r.Rulesets);
                Assert.NotNull(r.Error);
                Assert.Contains("Failed to parse hub search JSON", r.Error!);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task ListHubRulesets_Error_OnNonZeroExit()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(2, stderr: "hub unreachable"));

                var r = await SsgCli.ListHubRulesetsAsync(null);

                Assert.False(r.Ok);
                Assert.Equal("hub unreachable", r.Error);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task ListHubRulesets_TrimsQueryAndAppendsJsonFlag()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                IReadOnlyList<string>? seen = null;
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                {
                    seen = args;
                    return Task.FromResult(Cap(0, stdout: "[]"));
                };

                var r = await SsgCli.ListHubRulesetsAsync("  react  ");

                Assert.True(r.Ok);
                Assert.NotNull(seen);
                Assert.Equal(new[] { "hub", "search", "react", "--json" }, seen!);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task ListHubRulesets_F278_WithCategories_MapsIdAndCount()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                const string json =
                    "[{\"id\":\"secure-kit\",\"title\":\"Secure Kit\",\"author\":\"acme\"," +
                    "\"technologies\":[\"ts\"],\"rule_count\":4,\"download_count\":9," +
                    "\"categories\":[{\"id\":\"secrets\",\"count\":3},{\"id\":\"shell\",\"count\":0}]}]";
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: json));

                var r = await SsgCli.ListHubRulesetsAsync(null);

                Assert.True(r.Ok);
                var kit = Assert.Single(r.Rulesets!);
                Assert.NotNull(kit.Categories);
                Assert.Equal(2, kit.Categories!.Count);
                Assert.Equal("secrets", kit.Categories[0].Id);
                Assert.Equal(3, kit.Categories[0].Count);
                Assert.Equal("shell", kit.Categories[1].Id);
                Assert.Equal(0, kit.Categories[1].Count);

                var wire = System.Text.Json.JsonSerializer.Serialize(kit, Json.Options);
                Assert.Contains("\"categories\":[{\"id\":\"secrets\",\"count\":3},{\"id\":\"shell\",\"count\":0}]", wire);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task ListHubRulesets_F278_WithoutCategories_LeavesTheListNull()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                const string json =
                    "[{\"id\":\"bare\",\"title\":\"Bare\",\"author\":\"acme\"," +
                    "\"technologies\":[],\"rule_count\":1,\"download_count\":2}]";
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: json));

                var r = await SsgCli.ListHubRulesetsAsync(null);

                Assert.True(r.Ok);
                var bare = Assert.Single(r.Rulesets!);
                Assert.Null(bare.Categories);

                var wire = System.Text.Json.JsonSerializer.Serialize(bare, Json.Options);
                Assert.DoesNotContain("categories", wire);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task ListHubRulesets_F278_MalformedCategoryItems_AreDropped()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                const string json =
                    "[{\"id\":\"kit\",\"title\":\"Kit\",\"author\":\"acme\",\"technologies\":[]," +
                    "\"rule_count\":1,\"download_count\":1,\"categories\":[" +
                    "{\"id\":\"secrets\",\"count\":3}," +
                    "{\"id\":7,\"count\":1}," +
                    "{\"id\":\"neg\",\"count\":-1}," +
                    "{\"id\":\"frac\",\"count\":1.5}," +
                    "{\"id\":\"str\",\"count\":\"2\"}," +
                    "{\"count\":2}," +
                    "\"not-an-object\"," +
                    "{\"id\":\"extra\",\"count\":1,\"weight\":9}," +
                    "{\"id\":\"tail\",\"count\":5}]}]";
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: json));

                var r = await SsgCli.ListHubRulesetsAsync(null);

                Assert.True(r.Ok);
                var kit = Assert.Single(r.Rulesets!);
                Assert.NotNull(kit.Categories);
                Assert.Equal(
                    new[] { "secrets", "extra", "tail" },
                    kit.Categories!.Select(c => c.Id).ToArray());
                Assert.Equal(new long[] { 3, 1, 5 }, kit.Categories!.Select(c => (long)c.Count).ToArray());

                var wire = System.Text.Json.JsonSerializer.Serialize(kit, Json.Options);
                Assert.DoesNotContain("weight", wire);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task ListHubRulesets_F278_CapsCategoriesAt128()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                var items = Enumerable.Range(0, 130)
                    .Select(i => $"{{\"id\":\"c{i}\",\"count\":{i}}}");
                var json =
                    "[{\"id\":\"big\",\"title\":\"Big\",\"author\":\"acme\",\"technologies\":[]," +
                    "\"rule_count\":0,\"download_count\":0,\"categories\":[" +
                    string.Join(",", items) + "]}]";
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: json));

                var r = await SsgCli.ListHubRulesetsAsync(null);

                Assert.True(r.Ok);
                var big = Assert.Single(r.Rulesets!);
                Assert.NotNull(big.Categories);
                Assert.Equal(128, big.Categories!.Count);
                Assert.Equal("c0", big.Categories[0].Id);
                Assert.Equal("c127", big.Categories[127].Id);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task ListHubRulesets_F281_CategoryIdLimitCountsCodePoints()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                const string emoji = "😀";
                var id128 = string.Concat(Enumerable.Repeat(emoji, 128));
                var id129 = string.Concat(Enumerable.Repeat(emoji, 129));
                var json =
                    "[{\"id\":\"kit\",\"title\":\"Kit\",\"author\":\"acme\",\"technologies\":[]," +
                    "\"rule_count\":1,\"download_count\":1,\"categories\":[" +
                    "{\"id\":\"" + id129 + "\",\"count\":1}," +
                    "{\"id\":\"" + id128 + "\",\"count\":2}]}]";
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: json));

                var r = await SsgCli.ListHubRulesetsAsync(null);

                Assert.True(r.Ok);
                var kit = Assert.Single(r.Rulesets!);
                var category = Assert.Single(kit.Categories!);
                Assert.Equal(id128, category.Id);
                Assert.Equal(2, category.Count);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task ListHubRulesets_F288_CountIsAnIntegerUpTo2Pow53Minus1()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                const string json =
                    "[{\"id\":\"kit\",\"title\":\"Kit\",\"author\":\"acme\",\"technologies\":[]," +
                    "\"rule_count\":1,\"download_count\":1,\"categories\":[" +
                    "{\"id\":\"big\",\"count\":3000000000}," +
                    "{\"id\":\"max\",\"count\":9007199254740991}," +
                    "{\"id\":\"over\",\"count\":9007199254740992}," +
                    "{\"id\":\"frac\",\"count\":3.0}," +
                    "{\"id\":\"exp\",\"count\":1e2}]}]";
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: json));

                var r = await SsgCli.ListHubRulesetsAsync(null);

                Assert.True(r.Ok);
                var kit = Assert.Single(r.Rulesets!);
                Assert.Equal(new[] { "big", "max" }, kit.Categories!.Select(c => c.Id).ToArray());
                Assert.Equal(
                    new long[] { 3000000000L, 9007199254740991L },
                    kit.Categories!.Select(c => (long)c.Count).ToArray());

                var wire = System.Text.Json.JsonSerializer.Serialize(kit, Json.Options);
                Assert.Contains("\"count\":9007199254740991", wire);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    private const string HubV1Input = """
[
 {"id":"ok","title":"T","author":"A","technologies":["go","ts"],"rule_count":3,"download_count":10,"categories":[{"id":"secrets","count":2}]},
 5, null, "x", [1],
 {"title":"no id"},
 {"id":7},
 {"id":"","title":null,"author":5,"technologies":"go","rule_count":"7","download_count":true},
 {"id":"neg","rule_count":-1,"download_count":1.5},
 {"id":"flt","rule_count":3.0,"download_count":1e2},
 {"id":"big","rule_count":9007199254740991,"download_count":9007199254740992},
 {"id":"tech","technologies":[null,1,true,{},[],"","py"]},
 {"id":"cat0","categories":[]},
 {"id":"catbad","categories":[{"id":"a","count":3.0},{"id":"b","count":-1},{"id":"c"},{"id":5,"count":1},"s",{"id":"d","count":9007199254740991,"extra":1}]},
 {"id":"catnull","categories":null},
 {"ID":"case","Rule_Count":5}
]
""";

    private const string HubV1Expected = """
[
 {"id":"ok","title":"T","author":"A","technologies":["go","ts"],"ruleCount":3,"downloadCount":10,"categories":[{"id":"secrets","count":2}]},
 {"id":"","title":"","author":"unknown","technologies":[],"ruleCount":0,"downloadCount":0},
 {"id":"neg","title":"neg","author":"unknown","technologies":[],"ruleCount":0,"downloadCount":0},
 {"id":"flt","title":"flt","author":"unknown","technologies":[],"ruleCount":0,"downloadCount":0},
 {"id":"big","title":"big","author":"unknown","technologies":[],"ruleCount":9007199254740991,"downloadCount":0},
 {"id":"tech","title":"tech","author":"unknown","technologies":["","py"],"ruleCount":0,"downloadCount":0},
 {"id":"cat0","title":"cat0","author":"unknown","technologies":[],"ruleCount":0,"downloadCount":0,"categories":[]},
 {"id":"catbad","title":"catbad","author":"unknown","technologies":[],"ruleCount":0,"downloadCount":0,"categories":[{"id":"d","count":9007199254740991}]},
 {"id":"catnull","title":"catnull","author":"unknown","technologies":[],"ruleCount":0,"downloadCount":0}
]
""";

    private async Task<HubRulesetsResult> ListHubWithStdout(string stdout)
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: stdout));
                return await SsgCli.ListHubRulesetsAsync(null);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    private static void AssertWireEquals(string expectedJson, List<HubRulesetDto> actual)
    {
        var got = System.Text.Json.Nodes.JsonNode.Parse(
            System.Text.Json.JsonSerializer.Serialize(actual, Json.Options));
        var want = System.Text.Json.Nodes.JsonNode.Parse(expectedJson);
        Assert.True(System.Text.Json.Nodes.JsonNode.DeepEquals(want, got),
            $"expected {want} but got {got}");
    }

    private static void AssertContractResult(List<HubRulesetDto> rulesets)
    {
        using var doc = System.Text.Json.JsonDocument.Parse(
            System.Text.Json.JsonSerializer.Serialize(new { ok = true, rulesets }, Json.Options));
        Assert.Null(SsfwSchemas.ForResult(SsfwMethod.ListHubRulesets)(doc.RootElement, ""));
    }

    [Fact]
    public async Task ListHubRulesets_F289_VectorV1_MatchesTheSharedRuleSet()
    {
        var r = await ListHubWithStdout(HubV1Input);

        Assert.True(r.Ok);
        AssertWireEquals(HubV1Expected, r.Rulesets!);
        AssertContractResult(r.Rulesets!);
    }

    [Fact]
    public async Task ListHubRulesets_F289_VectorV2_IdTitleAndAuthorCountCodePoints()
    {
        const string e = "é";
        const string g = "😀";
        var id129a = string.Concat(Enumerable.Repeat("a", 129));
        var id128e = string.Concat(Enumerable.Repeat(e, 128));
        var title300g = string.Concat(Enumerable.Repeat(g, 300));
        var author200g = string.Concat(Enumerable.Repeat(g, 200));
        var json =
            "[{\"id\":\"" + id129a + "\"}," +
            "{\"id\":\"" + id128e + "\"}," +
            "{\"id\":\"long\",\"title\":\"" + title300g + "\",\"author\":\"" + author200g + "\"}]";

        var r = await ListHubWithStdout(json);

        Assert.True(r.Ok);
        Assert.Equal(2, r.Rulesets!.Count);
        Assert.Equal(id128e, r.Rulesets[0].Id);
        Assert.Equal(string.Concat(Enumerable.Repeat(g, 256)), r.Rulesets[1].Title);
        Assert.Equal(string.Concat(Enumerable.Repeat(g, 128)), r.Rulesets[1].Author);
        AssertContractResult(r.Rulesets);
    }

    [Fact]
    public async Task ListHubRulesets_F289_VectorV2_TechnologiesKeepFirst64()
    {
        const string g = "😀";
        var techs = string.Join(",", Enumerable.Range(0, 70).Select(i => $"\"t{i}\""));
        var json =
            "[{\"id\":\"tech\",\"technologies\":[" + techs + "]}," +
            "{\"id\":\"techg\",\"technologies\":[\"" + string.Concat(Enumerable.Repeat(g, 70)) + "\"]}]";

        var r = await ListHubWithStdout(json);

        Assert.True(r.Ok);
        Assert.Equal(64, r.Rulesets![0].Technologies.Count);
        Assert.Equal("t0", r.Rulesets[0].Technologies[0]);
        Assert.Equal("t63", r.Rulesets[0].Technologies[63]);
        Assert.Equal(string.Concat(Enumerable.Repeat(g, 64)), r.Rulesets[1].Technologies[0]);
        AssertContractResult(r.Rulesets);
    }

    [Fact]
    public async Task ListHubRulesets_F289_VectorV2_CategoriesKeepFirst128Valid()
    {
        var cats = string.Join(",", Enumerable.Range(0, 130).Select(i => $"{{\"id\":\"c{i}\",\"count\":1}}"));
        var json = "[{\"id\":\"cats\",\"categories\":[{\"id\":5,\"count\":1}," + cats + "]}]";

        var r = await ListHubWithStdout(json);

        Assert.True(r.Ok);
        var kit = Assert.Single(r.Rulesets!);
        Assert.Equal(128, kit.Categories!.Count);
        Assert.Equal("c0", kit.Categories[0].Id);
        Assert.Equal("c127", kit.Categories[127].Id);
        AssertContractResult(r.Rulesets!);
    }

    [Fact]
    public async Task ListHubRulesets_F289_VectorV2_ListKeepsFirst500Kept()
    {
        var parts = new List<string> { "5" };
        for (var i = 0; i <= 500; i++)
        {
            parts.Add("{\"id\":\"i" + i + "\"}");
            if (i == 250) parts.Add("{\"title\":\"no id\"}");
        }
        parts.Add("{\"id\":7}");
        var json = "[" + string.Join(",", parts) + "]";

        var r = await ListHubWithStdout(json);

        Assert.True(r.Ok);
        Assert.Equal(500, r.Rulesets!.Count);
        Assert.Equal("i0", r.Rulesets[0].Id);
        Assert.Equal("i499", r.Rulesets[499].Id);
        AssertContractResult(r.Rulesets);
    }

    [Theory]
    [InlineData("", false)]
    [InlineData("{", false)]
    [InlineData("{}", true)]
    [InlineData("\"s\"", true)]
    [InlineData("5", true)]
    [InlineData("null", true)]
    [InlineData("[]", true)]
    public async Task ListHubRulesets_F289_VectorV3_RootShapes(string stdout, bool expectOk)
    {
        var r = await ListHubWithStdout(stdout);

        Assert.Equal(expectOk, r.Ok);
        if (expectOk)
        {
            Assert.Empty(r.Rulesets!);
            AssertContractResult(r.Rulesets!);
        }
    }

    [Fact]
    public async Task ListHubRulesets_F282_TitleAndAuthorAreClampedToTheContract()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                const string emoji = "😀";
                var title = string.Concat(Enumerable.Repeat(emoji, 257));
                var author = new string('a', 130);
                var json =
                    "[{\"id\":\"long\",\"title\":\"" + title + "\",\"author\":\"" + author + "\"," +
                    "\"technologies\":[],\"rule_count\":1,\"download_count\":1}]";
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: json));

                var r = await SsgCli.ListHubRulesetsAsync(null);

                Assert.True(r.Ok);
                var item = Assert.Single(r.Rulesets!);
                Assert.Equal(string.Concat(Enumerable.Repeat(emoji, 256)), item.Title);
                Assert.Equal(new string('a', 128), item.Author);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task ListHubRulesets_F282_TechnologiesAreClampedToTheContract()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                const string emoji = "😀";
                var tags = new List<string>
                {
                    new string('t', 70),
                    string.Concat(Enumerable.Repeat(emoji, 65)),
                };
                tags.AddRange(Enumerable.Range(2, 68).Select(i => $"tag{i}"));
                var techJson = string.Join(",", tags.Select(t => "\"" + t + "\""));
                var json =
                    "[{\"id\":\"techy\",\"title\":\"Techy\",\"author\":\"acme\",\"technologies\":[" + techJson + "]," +
                    "\"rule_count\":1,\"download_count\":1}]";
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: json));

                var r = await SsgCli.ListHubRulesetsAsync(null);

                Assert.True(r.Ok);
                var item = Assert.Single(r.Rulesets!);
                Assert.Equal(64, item.Technologies.Count);
                Assert.Equal(new string('t', 64), item.Technologies[0]);
                Assert.Equal(string.Concat(Enumerable.Repeat(emoji, 64)), item.Technologies[1]);
                Assert.Equal("tag2", item.Technologies[2]);
                Assert.Equal("tag63", item.Technologies[63]);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task ListHubRulesets_F285_DropsRulesetIdOver128CodePoints()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                const string emoji = "😀";
                var id129 = new string('a', 129);
                var id128 = string.Concat(Enumerable.Repeat(emoji, 128));
                var json =
                    "[{\"id\":\"" + id129 + "\",\"title\":\"Long\",\"author\":\"acme\",\"technologies\":[]," +
                    "\"rule_count\":1,\"download_count\":1}," +
                    "{\"id\":\"normal\",\"title\":\"Normal\",\"author\":\"acme\",\"technologies\":[]," +
                    "\"rule_count\":2,\"download_count\":2}," +
                    "{\"id\":\"" + id128 + "\",\"title\":\"Edge\",\"author\":\"acme\",\"technologies\":[]," +
                    "\"rule_count\":3,\"download_count\":3}]";
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: json));

                var r = await SsgCli.ListHubRulesetsAsync(null);

                Assert.True(r.Ok);
                Assert.Equal(2, r.Rulesets!.Count);
                Assert.Equal("normal", r.Rulesets[0].Id);
                Assert.Equal(id128, r.Rulesets[1].Id);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task ListHubRulesets_F285_CapsRulesetsAt500()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                var id129 = new string('a', 129);
                var items = new List<string>
                {
                    "{\"id\":\"" + id129 + "\",\"title\":\"Long\",\"author\":\"acme\",\"technologies\":[]," +
                    "\"rule_count\":0,\"download_count\":0}",
                };
                items.AddRange(Enumerable.Range(0, 501).Select(i =>
                    $"{{\"id\":\"r{i}\",\"title\":\"T\",\"author\":\"acme\",\"technologies\":[]," +
                    "\"rule_count\":0,\"download_count\":0}"));
                var json = "[" + string.Join(",", items) + "]";
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: json));

                var r = await SsgCli.ListHubRulesetsAsync(null);

                Assert.True(r.Ok);
                Assert.Equal(500, r.Rulesets!.Count);
                Assert.Equal("r0", r.Rulesets[0].Id);
                Assert.Equal("r499", r.Rulesets[499].Id);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task DetectAgents_ParsesDetectedHealthyAndPlainLines()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());

                const string listing =
                    "claude-code [detected ✓]\n" +
                    "cursor [detected, unhealthy]\n" +
                    "codex\n" +
                    "not-a-real-agent [detected ✓]\n";
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(0, stdout: listing));

                var map = await SsgCli.DetectAgentsAsync();

                Assert.True(map.ContainsKey("claude-code"));
                Assert.True(map["claude-code"].Detected);
                Assert.True(map["claude-code"].Healthy);

                Assert.True(map.ContainsKey("cursor"));
                Assert.True(map["cursor"].Detected);
                Assert.False(map["cursor"].Healthy);

                Assert.True(map.ContainsKey("codex"));
                Assert.False(map["codex"].Detected);
                Assert.False(map["codex"].Healthy);

                Assert.False(map.ContainsKey("not-a-real-agent"));
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public async Task DetectAgents_EmptyMap_OnSpawnError()
    {
        using var env = new EnvScope("SSG_BIN");
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                env.Set("SSG_BIN", RealBinaryPath());
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                    Task.FromResult(Cap(null, spawnError: "ssg gone"));

                var map = await SsgCli.DetectAgentsAsync();

                Assert.Empty(map);
            }
        }
        finally { SsgCli.CaptureSplitHook = null; }
    }

    [Fact]
    public void RemoveWindowsDesktopShortcut_Attempted_NotPresent_WhenAbsent()
    {
        using var env = new EnvScope("USERPROFILE");
        var fakeProfile = TestEnv.NewTempDir("ssgcli-profile");
        try
        {
            lock (TestEnv.EnvGate)
            {
                env.Set("USERPROFILE", fakeProfile);

                var (attempted, detail) = SsgCli.RemoveWindowsDesktopShortcut();

                Assert.True(attempted);
                Assert.Contains("not present", detail);
                Assert.Contains("SigmaShake Desktop.lnk", detail);
            }
        }
        finally { TestEnv.TryDeleteDir(fakeProfile); }
    }

    [Fact]
    public void RemoveWindowsDesktopShortcut_Removed_WhenFilePresent()
    {
        using var env = new EnvScope("USERPROFILE");
        var fakeProfile = TestEnv.NewTempDir("ssgcli-profile");
        try
        {
            lock (TestEnv.EnvGate)
            {
                env.Set("USERPROFILE", fakeProfile);

                var desktop = Path.Combine(fakeProfile, "Desktop");
                Directory.CreateDirectory(desktop);
                var lnk = Path.Combine(desktop, "SigmaShake Desktop.lnk");
                File.WriteAllText(lnk, "stub");

                var (attempted, detail) = SsgCli.RemoveWindowsDesktopShortcut();

                Assert.True(attempted);
                Assert.Contains("removed", detail);
                Assert.False(File.Exists(lnk));
            }
        }
        finally { TestEnv.TryDeleteDir(fakeProfile); }
    }

    [Fact]
    public async Task ForceDaemonRulesReload_Skipped_WhenPortNull()
    {
        var detail = await SsgCli.ForceDaemonRulesReloadAsync(null);
        Assert.Equal("skipped: daemon not yet up", detail);
    }

    [Fact]
    public async Task ForceDaemonRulesReload_Ok_OnHttp200()
    {
        using var env = new EnvScope("SSG_BIN");
        HttpListener? listener = null;
        try
        {
            string detail;
            int port = GetFreeLoopbackPort();
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                listener = StartHttpListener(port, 200);
                detail = await SsgCli.ForceDaemonRulesReloadAsync(port);
            }
            Assert.Equal("ok (HTTP 200)", detail);
        }
        finally { StopHttpListener(listener); }
    }

    [Fact]
    public async Task ForceDaemonRulesReload_Failed_OnHttp500()
    {
        HttpListener? listener = null;
        try
        {
            string detail;
            int port = GetFreeLoopbackPort();
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                listener = StartHttpListener(port, 500);
                detail = await SsgCli.ForceDaemonRulesReloadAsync(port);
            }
            Assert.Equal("failed: HTTP 500", detail);
        }
        finally { StopHttpListener(listener); }
    }

    [Fact]
    public async Task ForceDaemonRulesReload_Failed_WhenNothingListening()
    {
        int port = GetFreeLoopbackPort();
        string detail;
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("ssgcli");
            detail = await SsgCli.ForceDaemonRulesReloadAsync(port);
        }
        Assert.StartsWith("failed:", detail);
        Assert.DoesNotContain("HTTP", detail);
    }

    [Fact]
    public async Task ForceDaemonRulesReload_SendsToken_WhenPresent()
    {
        using var env = new EnvScope("SSG_BIN");
        HttpListener? listener = null;
        try
        {
            string detail;
            string? seenToken = null;
            int port = GetFreeLoopbackPort();
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("ssgcli");
                File.WriteAllText(home.Path("dashboard.token"), "{\"token\":\"tok-123\"}");

                listener = new HttpListener();
                listener.Prefixes.Add($"http://127.0.0.1:{port}/");
                listener.Start();
                _ = Task.Run(async () =>
                {
                    while (listener.IsListening)
                    {
                        HttpListenerContext ctx;
                        try { ctx = await listener.GetContextAsync().ConfigureAwait(false); }
                        catch { return; }
                        seenToken = ctx.Request.Headers["X-SigmaShake-Token"];
                        try
                        {
                            ctx.Response.StatusCode = 200;
                            ctx.Response.ContentLength64 = 0;
                            ctx.Response.OutputStream.Close();
                        }
                        catch { }
                    }
                });

                detail = await SsgCli.ForceDaemonRulesReloadAsync(port);
            }
            Assert.Equal("ok (HTTP 200)", detail);
            Assert.Equal("tok-123", seenToken);
        }
        finally { StopHttpListener(listener); }
    }

    [Theory]
    [InlineData("a", true)]
    [InlineData("good-id", true)]
    [InlineData("abc123", true)]
    [InlineData("React-Rules", true)]
    [InlineData("0lead", true)]
    [InlineData("", false)]
    [InlineData("BAD ID!", false)]
    [InlineData("-leading", false)]
    [InlineData("has space", false)]
    [InlineData("under_score", false)]
    [InlineData("path/traversal", false)]
    [InlineData("a.b", false)]
    public void HubRulesetIdRe_MatchesExpected(string id, bool expected)
    {
        Assert.Equal(expected, SsgCli.HubRulesetIdRe.IsMatch(id));
    }

    [Fact]
    public void HubRulesetIdRe_RejectsTooLongId()
    {
        var tooLong = new string('a', 64);
        Assert.False(SsgCli.HubRulesetIdRe.IsMatch(tooLong));

        var maxLen = new string('a', 63);
        Assert.True(SsgCli.HubRulesetIdRe.IsMatch(maxLen));
    }
}
