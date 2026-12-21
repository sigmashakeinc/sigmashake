#nullable enable

using System;
using System.Collections.Generic;
using System.IO;
using System.IO.Pipes;
using System.Linq;
using System.Security.AccessControl;
using System.Security.Principal;
using System.Text;
using System.Text.Json;
using System.Threading;
using System.Threading.Tasks;

using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Models;
using SigmaShake.Desktop.Rpc;
using SigmaShake.Desktop.Update;

using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class SecurityControlsTests
{
    private static readonly JsonElement EmptyParams = JsonDocument.Parse("{}").RootElement;

    private static JsonElement Params(string json) => JsonDocument.Parse(json).RootElement;

    private static JsonElement Wire(object? result) =>
        JsonDocument.Parse(JsonSerializer.Serialize(result, Json.Options)).RootElement;

    private sealed class RecordingRegistrar : IRpcRegistrar
    {
        public readonly Dictionary<string, Func<JsonElement, Task<object?>>> Handlers =
            new(StringComparer.Ordinal);

        public void Register(string method, Func<JsonElement, Task<object?>> handler) =>
            Handlers[method] = handler;
    }

    private sealed class StubSetupHost : ISetupHost
    {
        public SetupStatus? LastStatus => null;
        public string Version => "0.0.0-test";
        public readonly List<string> OpenedUrls = new();

        public Task RetryStartupAsync() => Task.CompletedTask;
        public void OpenStartupLog() { }
        public void OpenExternalUrl(string url) => OpenedUrls.Add(url);
    }

    private sealed class StubWizardHost : IWizardHost
    {
        public int? DashboardPort => null;
        public string DefaultProjectDir() => @"C:\fake\projects";
        public (bool ok, string? path, string? reason) PickDirectory(string startDir, string title) =>
            (true, @"C:\picked", null);
        public void ShowMainWindow(string path) { }
        public void FlushPendingFileOpens() { }
        public void CloseWizard() { }
    }

    [Theory]
    [InlineData("https://sigmashake.com/privacy")]
    [InlineData("https://docs.sigmashake.com")]
    [InlineData("https://a.b.sigmashake.com/x")]
    public void TrustedBrowserTarget_AcceptsHttpsSigmashakeFamily(string url)
    {
        Assert.True(UrlPolicy.IsTrustedBrowserTarget(url));
    }

    [Theory]
    [InlineData("https://billing.sigmashake.com/start-checkout")]
    [InlineData("HTTPS://ACCOUNTS.SIGMASHAKE.COM/")]
    [InlineData("https://hub.sigmashake.com/")]
    [InlineData("https://x.billing.sigmashake.com/")]
    [InlineData("http://sigmashake.com/")]
    [InlineData("https://evilsigmashake.com/")]
    [InlineData("https://sigmashake.com.evil.example/")]
    [InlineData("https://sigmashake.com" + "@evil.example/")]
    [InlineData("https://user:pw" + "@sigmashake.com/")]
    [InlineData("https://sigmashake.com:8443/")]
    [InlineData("https://evil.example/?u=https://sigmashake.com/")]
    [InlineData("https://127.0.0.1/")]
    [InlineData("file:///C:/Windows/System32/calc.exe")]
    [InlineData("ms-settings:network")]
    [InlineData("javascript:alert(1)")]
    [InlineData(@"\\attacker\share\setup.exe")]
    [InlineData("calc.exe")]
    [InlineData("https://sigmashake.com/ x")]
    [InlineData("https://sigmashake.com/\r\nHost: evil.example")]
    [InlineData("")]
    [InlineData(null)]
    public void TrustedBrowserTarget_RefusesEverythingElse(string? url)
    {
        Assert.False(UrlPolicy.IsTrustedBrowserTarget(url));
    }

    [Fact]
    public void TrustedBrowserTarget_NormalizesToCanonicalAbsoluteUri()
    {
        Assert.True(UrlPolicy.TryNormalizeTrustedBrowserTarget(
            "HTTPS://DOCS.SIGMASHAKE.COM/start?x=1", out var normalized));
        Assert.Equal("https://docs.sigmashake.com/start?x=1", normalized);
    }

    [Fact]
    public void TrustedBrowserTarget_BackslashAuthority_NeverLaunchesAForeignHost()
    {
        var accepted = UrlPolicy.TryNormalizeTrustedBrowserTarget(
            @"https://sigmashake.com\@evil.example/", out var normalized);

        if (!accepted)
        {
            Assert.Equal("", normalized);
            return;
        }

        var canonical = new Uri(normalized, UriKind.Absolute);
        Assert.Equal("sigmashake.com", canonical.Host);
        Assert.Equal("", canonical.UserInfo);
        Assert.DoesNotContain("evil.example", canonical.Host, StringComparison.OrdinalIgnoreCase);
    }

    [Theory]
    [InlineData("https://login.corp.example/cli/auth?state=abc&callback_port=51234", true)]
    [InlineData("https://login.corp.example:8443/device", true)]
    [InlineData("http://x.example/", false)]
    [InlineData("https://attacker:pw" + "@x.example/", false)]
    [InlineData("https://127.0.0.1/", false)]
    [InlineData("https://x.example/a b", false)]
    [InlineData("ftp://x.example/", false)]
    [InlineData("", false)]
    public void HttpsWebTarget_IsHttpsDnsHostWithoutUserinfo(string url, bool expected)
    {
        Assert.Equal(expected, UrlPolicy.IsHttpsWebTarget(url));
    }

    [Fact]
    public void ExternalLauncher_RefusedUrl_LaunchesNothing()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("sec-ext-refuse");
            var launched = new List<string>();

            foreach (var bad in new[]
            {
                "file:///C:/Windows/System32/calc.exe",
                "ms-settings:network",
                "https://evil.example/",
                "http://sigmashake.com/",
                "https://billing.sigmashake.com/start-checkout",
                "https://accounts.sigmashake.com/",
            })
            {
                Assert.False(ExternalLauncher.TryOpenTrusted(bad, launched.Add));
            }

            Assert.Empty(launched);
        }
    }

    [Fact]
    public void ExternalLauncher_AllowedUrl_LaunchesTheCanonicalUri()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("sec-ext-allow");
            var launched = new List<string>();

            Assert.True(ExternalLauncher.TryOpenTrusted("HTTPS://SIGMASHAKE.COM/privacy", launched.Add));

            Assert.Equal(new[] { "https://sigmashake.com/privacy" }, launched.ToArray());
        }
    }

    [Fact]
    public void ExternalLauncher_WebLink_RefusedShapes_LaunchNothing()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("sec-weblink-refuse");
            var launched = new List<string>();

            foreach (var bad in new[]
            {
                "file:///C:/Windows/System32/calc.exe",
                "ms-settings:network",
                "javascript:alert(1)",
                "\\\\evil.example\\share\\payload.exe",
                "https://user:pw" + "@evil.example/",
                "https://evil.example/a b",
                "https://evil.example/a\r\nb",
                "https://127.0.0.1:5599/",
                "https://localhost/",
                "https://[::1]/",
                "https://192.0.2.1/",
            })
            {
                Assert.False(ExternalLauncher.TryOpenWebLink(bad, launched.Add), bad);
            }

            Assert.Empty(launched);
        }
    }

    [Fact]
    public void ExternalLauncher_WebLink_AllowedUrl_LaunchesTheCanonicalUri()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("sec-weblink-allow");
            var launched = new List<string>();

            Assert.True(ExternalLauncher.TryOpenWebLink("HTTPS://Docs.Example.ORG/a/../b", launched.Add));
            Assert.True(ExternalLauncher.TryOpenWebLink("http://example.org/x", launched.Add));

            Assert.Equal(new[] { "https://docs.example.org/b", "http://example.org/x" }, launched.ToArray());
        }
    }

    [Fact]
    public void DesktopWindow_RendererLinks_GoThroughTheWebLinkLauncher()
    {
        var src = File.ReadAllText(FindSource("Ui", "DesktopWindow.cs"));
        Assert.DoesNotContain("Process.Start", src);
        Assert.Equal(2, CountOccurrences(src, "ExternalLauncher.TryOpenWebLink("));
    }

    private static string FindSource(params string[] parts)
    {
        var dir = AppContext.BaseDirectory;
        while (dir is not null)
        {
            var candidate = Path.Combine(new[] { dir, "src", "SigmaShake.Desktop" }.Concat(parts).ToArray());
            if (File.Exists(candidate)) return candidate;
            dir = Path.GetDirectoryName(dir);
        }
        throw new FileNotFoundException(string.Join("/", parts));
    }

    private static int CountOccurrences(string text, string needle)
    {
        var count = 0;
        for (var i = text.IndexOf(needle, StringComparison.Ordinal); i >= 0;
             i = text.IndexOf(needle, i + needle.Length, StringComparison.Ordinal))
        {
            count++;
        }
        return count;
    }

    [Fact]
    public void Updater_ProductionHandler_DoesNotFollowRedirects()
    {
        using var handler = Updater.CreateUpdateHandler();
        Assert.False(handler.AllowAutoRedirect);
    }

    [Fact]
    public async Task Updater_ProductionHandler_302ToAnotherLoopbackTarget_MakesNoOffHostRequest()
    {
        var target = new System.Net.Sockets.TcpListener(System.Net.IPAddress.Loopback, 0);
        var origin = new System.Net.Sockets.TcpListener(System.Net.IPAddress.Loopback, 0);
        target.Start();
        origin.Start();
        try
        {
            var targetPort = ((System.Net.IPEndPoint)target.LocalEndpoint).Port;
            var originPort = ((System.Net.IPEndPoint)origin.LocalEndpoint).Port;

            var serve = Task.Run(async () =>
            {
                using var conn = await origin.AcceptTcpClientAsync();
                var stream = conn.GetStream();
                var buf = new byte[4096];
                _ = await stream.ReadAsync(buf, 0, buf.Length);
                var reply = "HTTP/1.1 302 Found\r\n"
                    + $"Location: http://127.0.0.1:{targetPort}/off-host\r\n"
                    + "Content-Length: 4\r\nConnection: close\r\n\r\nbody";
                var bytes = Encoding.ASCII.GetBytes(reply);
                await stream.WriteAsync(bytes, 0, bytes.Length);
            });

            using var http = new System.Net.Http.HttpClient(Updater.CreateUpdateHandler(), disposeHandler: true)
            {
                Timeout = TimeSpan.FromSeconds(4),
            };
            using var resp = await http.GetAsync(
                $"http://127.0.0.1:{originPort}/desktop/windows/latest.json",
                System.Net.Http.HttpCompletionOption.ResponseHeadersRead);
            await serve;

            Assert.Equal(System.Net.HttpStatusCode.Found, resp.StatusCode);
            Assert.False(resp.IsSuccessStatusCode);
            Assert.False(target.Pending());
        }
        finally
        {
            origin.Stop();
            target.Stop();
        }
    }

    [Fact]
    public void WebHost_BrowserHardening_AutofillAndPasswordSaveAreOff()
    {
        var (autofill, passwordSave) = SigmaShake.Desktop.Ui.WebHost.BrowserHardeningSettings();
        Assert.False(autofill);
        Assert.False(passwordSave);
    }

    [Fact]
    public void DesktopWindow_AppliesBrowserHardening_ToEveryWindow()
    {
        var src = File.ReadAllText(FindSource("Ui", "DesktopWindow.cs"));
        Assert.Equal(1, CountOccurrences(src, "WebHost.ApplyBrowserHardening(Web.CoreWebView2)"));
    }

    [Theory]
    [InlineData("openSubscribeUrl")]
    [InlineData("signInAndRetry")]
    [InlineData("signInWithToken")]
    [InlineData("activateSubscription")]
    [InlineData("getInitialAuthState")]
    public async Task RemovedSubscribeAndSignInMethods_AreNotRegistered_AndNothingReachesTheHost(string method)
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("sec-sub-none");
            var host = new StubSetupHost();
            var reg = new RecordingRegistrar();
            new SetupRpcHandler(host).Register(reg);

            Assert.False(reg.Handlers.ContainsKey(method));
            Assert.Empty(host.OpenedUrls);
        }
    }

    [Theory]
    [InlineData("https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v1.2.3/SigmaShakeDesktop-Setup-1.2.3.exe")]
    [InlineData("HTTPS://GITHUB.COM/sigmashakeinc/sigmashake/releases/download/desktop-windows-v1.2.3/Setup.exe")]
    public void InstallerUrl_PinnedHostAndPrefix_IsAllowed(string url)
    {
        Assert.True(UpdateUrlPolicy.IsAllowedInstallerUrl(url));
    }

    [Theory]
    [InlineData("https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest.json", true)]
    [InlineData("https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest-1.2.3.sig.json", true)]
    [InlineData("https://github.com/sigmashakeinc/sigmashake/releases/download/updates/", false)]
    [InlineData("https://github.com/sigmashakeinc/sigmashake/releases/download/other/desktop-windows-latest.json", false)]
    [InlineData("https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v1.2.3/Setup.exe", false)]
    [InlineData("http://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest.json", false)]
    [InlineData("https://example.github.io/updates/desktop/windows/latest.json", false)]
    [InlineData("https://download.sigmashake.com/desktop/windows/latest.json", false)]
    [InlineData(null, false)]
    public void ManifestUrl_AcceptsOnlyTheUpdatesReleaseOnGithub(string? url, bool allowed)
    {
        Assert.Equal(allowed, UpdateUrlPolicy.IsAllowedManifestUrl(url));
    }

    [Theory]
    [InlineData("http://github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v1.2.3/Setup.exe")]
    [InlineData("https://github.com.evil.example/sigmashakeinc/sigmashake/releases/download/desktop-windows-v1.2.3/Setup.exe")]
    [InlineData("https://evil.example/sigmashakeinc/sigmashake/releases/download/desktop-windows-v1.2.3/Setup.exe")]
    [InlineData("https://github.com" + "@evil.example/sigmashakeinc/sigmashake/releases/download/desktop-windows-v1.2.3/Setup.exe")]
    [InlineData("https://user:pw" + "@github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v1.2.3/Setup.exe")]
    [InlineData("https://github.com:8443/sigmashakeinc/sigmashake/releases/download/desktop-windows-v1.2.3/Setup.exe")]
    [InlineData("https://github.com/evil/sigmashake/releases/download/desktop-windows-v1.2.3/Setup.exe")]
    [InlineData("https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v1.2.3/Setup.exe")]
    [InlineData("https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v")]
    [InlineData("https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v1.2.3/../../../evil/Setup.exe")]
    [InlineData("https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v1.2.3/a%2f..%2fb.exe")]
    [InlineData("https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v1.2.3/Set up.exe")]
    [InlineData("https://example.github.io/other/Setup.exe")]
    [InlineData("https://github.com/sigmashakeinc/sigmashake/releases/download/updates/")]
    [InlineData("https://github.com/sigmashakeinc/sigmashake/releases/download/updates/Setup.exe")]
    [InlineData("https://release-assets.githubusercontent.com/github-production-release-asset/1/Setup.exe")]
    [InlineData("https://download.sigmashake.com/desktop/windows/Setup.exe")]
    [InlineData("file:///C:/Setup.exe")]
    [InlineData("")]
    [InlineData(null)]
    public void InstallerUrl_AnythingElse_IsRefused(string? url)
    {
        Assert.False(UpdateUrlPolicy.IsAllowedInstallerUrl(url));
    }

    [Fact]
    public void ArgvPipe_ParseForwarded_AcceptsAStringArray()
    {
        var parsed = ArgvPipe.ParseForwarded("[\"sigmashake://open\",\"--flag\"]");
        Assert.Equal(new[] { "sigmashake://open", "--flag" }, parsed);
    }

    [Theory]
    [InlineData("")]
    [InlineData("   ")]
    [InlineData("{}")]
    [InlineData("\"just a string\"")]
    [InlineData("[]")]
    [InlineData("[null]")]
    [InlineData("[1,2]")]
    [InlineData("not json")]
    public void ArgvPipe_ParseForwarded_RejectsEverythingThatIsNotAStringArray(string line)
    {
        Assert.Null(ArgvPipe.ParseForwarded(line));
    }

    [Fact]
    public void ArgvPipe_ParseForwarded_RejectsMoreThanMaxArgs()
    {
        var tooMany = "[" + string.Join(",", Enumerable.Repeat("\"a\"", ArgvPipe.MaxArgs + 1)) + "]";
        var atCap = "[" + string.Join(",", Enumerable.Repeat("\"a\"", ArgvPipe.MaxArgs)) + "]";

        Assert.Null(ArgvPipe.ParseForwarded(tooMany));
        Assert.Equal(ArgvPipe.MaxArgs, ArgvPipe.ParseForwarded(atCap)!.Length);
    }

    [Fact]
    public async Task ArgvPipe_ReadBounded_StopsAtTheCap()
    {
        using var atCap = new MemoryStream(Encoding.UTF8.GetBytes(new string('a', ArgvPipe.MaxLineBytes)));
        var ok = await ArgvPipe.ReadBoundedAsync(atCap, CancellationToken.None);
        Assert.NotNull(ok);
        Assert.Equal(ArgvPipe.MaxLineBytes, ok!.Length);

        using var overCap = new MemoryStream(Encoding.UTF8.GetBytes(new string('a', ArgvPipe.MaxLineBytes * 4)));
        var refused = await ArgvPipe.ReadBoundedAsync(overCap, CancellationToken.None);
        Assert.Null(refused);
        Assert.True(overCap.Position <= ArgvPipe.MaxLineBytes + 1);
    }

    private static string UniquePipe() => "sigmashake-desktop-test-" + Guid.NewGuid().ToString("N");

    [Fact]
    public async Task ArgvPipe_RealPair_DeliversTheArgv()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("sec-pipe-ok");
            var name = UniquePipe();
            using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(3));
            using var server = ArgvPipe.CreateServer(name);

            var receive = Task.Run(() => ArgvPipe.ReceiveOneAsync(server, cts.Token), cts.Token);
            SingleInstance.ForwardArgsToPrimary(new[] { "sigmashake://deep/link", "value with space" }, name);

            Assert.Equal(
                new[] { "sigmashake://deep/link", "value with space" },
                await receive);
        }
    }

    [Fact]
    public async Task ArgvPipe_OversizedDelivery_IsDroppedWithoutUnboundedBuffering()
    {
        await using var gate = await TestEnv.AcquireEnvGateAsync();
        using var home = new TempHomeScope("sec-pipe-big");
        var name = UniquePipe();
        using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(3));
        var server = ArgvPipe.CreateServer(name);

        var receive = Task.Run(() => ArgvPipe.ReceiveOneAsync(server, cts.Token), cts.Token);

        var writer = Task.Run(() =>
        {
            try
            {
                using var client = ArgvPipe.CreateClient(name);
                client.Connect(1000);
                var payload = Encoding.UTF8.GetBytes("[\"" + new string('a', ArgvPipe.MaxLineBytes + 1024) + "\"]");
                client.Write(payload, 0, payload.Length);
                client.Flush();
            }
            catch (IOException)
            {
            }
        });

        Assert.Null(await receive.WaitAsync(TimeSpan.FromSeconds(3)));
        await writer.WaitAsync(TimeSpan.FromSeconds(2));
    }

    [Fact]
    public async Task ArgvPipe_MalformedDelivery_IsDropped()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("sec-pipe-bad");
            var name = UniquePipe();
            using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(3));
            using var server = ArgvPipe.CreateServer(name);

            var receive = Task.Run(() => ArgvPipe.ReceiveOneAsync(server, cts.Token), cts.Token);
            using (var client = ArgvPipe.CreateClient(name))
            {
                client.Connect(1000);
                var payload = Encoding.UTF8.GetBytes("{\"not\":\"an array\"}");
                client.Write(payload, 0, payload.Length);
                client.Flush();
            }

            Assert.Null(await receive);
        }
    }

    [Fact]
    public async Task ArgvPipe_StalledPeer_IsDroppedAtTheReadDeadline_AndTheListenerSurvives()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("sec-pipe-stall");
            var name = UniquePipe();
            using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(3));
            using var server = ArgvPipe.CreateServer(name);

            var receive = Task.Run(
                () => ArgvPipe.ReceiveOneAsync(server, cts.Token, TimeSpan.FromMilliseconds(150)),
                cts.Token);
            using var client = ArgvPipe.CreateClient(name);
            client.Connect(1000);

            Assert.Null(await receive);
            Assert.False(cts.IsCancellationRequested);
        }
    }

    [Fact]
    public void ArgvPipe_ServerDacl_GrantsNoBroadPrincipal()
    {
        var name = UniquePipe();
        using var server = ArgvPipe.CreateServer(name);

        var broad = new[]
        {
            new SecurityIdentifier(WellKnownSidType.WorldSid, null),
            new SecurityIdentifier(WellKnownSidType.AnonymousSid, null),
            new SecurityIdentifier(WellKnownSidType.AuthenticatedUserSid, null),
            new SecurityIdentifier(WellKnownSidType.BuiltinUsersSid, null),
        };

        var rules = server.GetAccessControl()
            .GetAccessRules(includeExplicit: true, includeInherited: true, typeof(SecurityIdentifier))
            .Cast<PipeAccessRule>()
            .ToList();

        Assert.NotEmpty(rules);
        foreach (var rule in rules)
        {
            Assert.DoesNotContain(broad, sid => sid.Equals(rule.IdentityReference));
        }
    }

    [Fact]
    public void RpcLimits_IsOversized_FlipsExactlyAboveTheCap()
    {
        Assert.False(RpcLimits.IsOversized(null));
        Assert.False(RpcLimits.IsOversized(""));
        Assert.False(RpcLimits.IsOversized(new string('a', RpcLimits.MaxMessageChars)));
        Assert.True(RpcLimits.IsOversized(new string('a', RpcLimits.MaxMessageChars + 1)));
    }

    [Fact]
    public void RpcLimits_IsOversizedSsfw_FlipsExactlyAboveTheSsfwCap()
    {
        Assert.Equal(16 * 1024 * 1024 + 64 * 1024, RpcLimits.MaxSsfwMessageChars);
        Assert.False(RpcLimits.IsOversizedSsfw(null));
        Assert.False(RpcLimits.IsOversizedSsfw(new string('a', RpcLimits.MaxMessageChars + 1)));
        Assert.False(RpcLimits.IsOversizedSsfw(new string('a', RpcLimits.MaxSsfwMessageChars)));
        Assert.True(RpcLimits.IsOversizedSsfw(new string('a', RpcLimits.MaxSsfwMessageChars + 1)));
    }

    [Fact]
    public void RpcRateLimiter_AllowsTheBurst_ThenRefuses_ThenRefills()
    {
        long now = 1_000;
        var limiter = new RpcRateLimiter(capacity: 3, refillPerSecond: 2, nowMs: () => now);

        Assert.True(limiter.TryAcquire());
        Assert.True(limiter.TryAcquire());
        Assert.True(limiter.TryAcquire());
        Assert.False(limiter.TryAcquire());

        now += 100;
        Assert.False(limiter.TryAcquire());

        now += 500;
        Assert.True(limiter.TryAcquire());
        Assert.False(limiter.TryAcquire());
    }

    [Fact]
    public void RpcRateLimiter_LongIdle_NeverBanksMoreThanTheCapacity()
    {
        long now = 0;
        var limiter = new RpcRateLimiter(capacity: 3, refillPerSecond: 50, nowMs: () => now);
        for (var i = 0; i < 3; i++) Assert.True(limiter.TryAcquire());

        now += 3_600_000;

        for (var i = 0; i < 3; i++) Assert.True(limiter.TryAcquire());
        Assert.False(limiter.TryAcquire());
    }

    [Fact]
    public void RpcRateLimiter_ClockGoingBackwards_DoesNotMintTokens()
    {
        long now = 10_000;
        var limiter = new RpcRateLimiter(capacity: 1, refillPerSecond: 1, nowMs: () => now);
        Assert.True(limiter.TryAcquire());

        now = 0;
        Assert.False(limiter.TryAcquire());
    }

    [Fact]
    public void RpcMethodSets_SetupAndWizard_AreDisjoint_AndPinned()
    {
        var setup = new RecordingRegistrar();
        new SetupRpcHandler(new StubSetupHost()).Register(setup);
        var wizard = new RecordingRegistrar();
        new WizardRpcHandler(new StubWizardHost()).Register(wizard);

        Assert.Empty(setup.Handlers.Keys.Intersect(wizard.Handlers.Keys, StringComparer.Ordinal));

        Assert.Equal(10, setup.Handlers.Count);
        Assert.Equal(19, wizard.Handlers.Count);
    }

    [Theory]
    [InlineData(
        "opening sigmashake://activate?license=eyJ" + "fakeHeader.eyJ" + "fakePayload.fakeSig done",
        "opening sigmashake://activate?license=[redacted] done")]
    [InlineData("GET /?token=abc123&x=1", "GET /?token=[redacted]&x=1")]
    [InlineData("argv --install-token=abc123 next", "argv --install-token=[redacted] next")]
    [InlineData("Authorization: Bearer abcdefgh12345678 sent", "Authorization: Bearer [redacted] sent")]
    [InlineData("{\"token\":\"s3cr3t\",\"ok\":true}", "{\"token\":\"[redacted]\",\"ok\":true}")]
    [InlineData(
        "got eyJ" + "fakeHeaderExample.eyJ" + "fakePayloadExample.fakeSignatureExample ok",
        "got [redacted-jwt] ok")]
    public void Redact_MasksCredentialShapes(string input, string expected)
    {
        Assert.Equal(expected, Logging.Redact(input));
    }

    [Theory]
    [InlineData("spawn failed code=5 path=C:\\x")]
    [InlineData("auth url state=abc&callback_port=51234")]
    [InlineData("ssg exited with code 1")]
    [InlineData("")]
    public void Redact_LeavesOrdinaryDiagnosticsAlone(string input)
    {
        Assert.Equal(input, Logging.Redact(input));
    }

    [Fact]
    public void Redact_NullIsEmpty_AndAHugeLineStillReturns()
    {
        Assert.Equal("", Logging.Redact(null));

        var huge = new string('a', 200_000);
        Assert.Equal(new string('a', 8192) + " [line truncated]", Logging.Redact(huge));
    }

    [Fact]
    public void Log_WritesTheRedactedLine_NeverTheSecret()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("sec-log-redact");

            Logging.Log("deep link sigmashake://activate?license=SUPERSECRETVALUE9 received");

            var text = TestEnv.ReadAllTextShared(Logging.LogFilePathForToday());
            Assert.DoesNotContain("SUPERSECRETVALUE9", text);
            Assert.Contains("license=[redacted]", text);
        }
    }

    [Fact]
    public void WizardState_CorruptFile_RestoresTheLastGoodCopy_AndRepairsThePrimary()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("sec-wiz-restore");
            WizardState.Save(s => { s.Profile = "developer"; s.SetupCompleted = true; });
            var path = home.Path("wizard.json");

            File.WriteAllText(path, "{\"profile\":\"dev");

            var loaded = WizardState.Load();

            Assert.Equal("developer", loaded.Profile);
            Assert.True(loaded.SetupCompleted);
            using var doc = JsonDocument.Parse(File.ReadAllText(path));
            Assert.Equal("developer", doc.RootElement.GetProperty("profile").GetString());
        }
    }

    [Fact]
    public void WizardState_SaveOverACorruptFile_KeepsTheRestoredFieldsAndAppliesThePatch()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("sec-wiz-save-over");
            WizardState.Save(s => { s.Profile = "developer"; s.SetupCompleted = true; });
            File.WriteAllText(home.Path("wizard.json"), "\0\0\0\0");

            var merged = WizardState.Save(s => s.Agent = "claude");

            Assert.Equal("developer", merged.Profile);
            Assert.Equal("claude", merged.Agent);
            Assert.True(merged.SetupCompleted);
        }
    }

    [Fact]
    public void WizardState_DeletedFile_IsADeliberateReset_NotARestore()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("sec-wiz-deleted");
            WizardState.Save(s => { s.Profile = "developer"; s.SetupCompleted = true; });
            File.Delete(home.Path("wizard.json"));

            Assert.False(WizardState.Load().SetupCompleted);
            Assert.Null(WizardState.Load().Profile);
        }
    }

    [Fact]
    public void WizardState_CorruptPrimaryAndCorruptBackup_FallsBackToFreshState()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("sec-wiz-both-bad");
            WizardState.Save(s => { s.Profile = "developer"; s.SetupCompleted = true; });
            File.WriteAllText(home.Path("wizard.json"), "{not json");
            File.WriteAllText(home.Path("wizard.json.bak"), "[1,2,3]");

            var loaded = WizardState.Load();

            Assert.False(loaded.SetupCompleted);
            Assert.Null(loaded.Profile);
        }
    }

    [Fact]
    public void WizardState_ABadWrite_NeverReplacesAGoodBackup()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("sec-wiz-backup-guard");
            WizardState.Save(s => { s.Profile = "developer"; s.SetupCompleted = true; });
            var backup = File.ReadAllText(home.Path("wizard.json.bak"));

            File.WriteAllText(home.Path("wizard.json"), "{broken");
            WizardState.Save(s => s.Agent = "claude");

            using var doc = JsonDocument.Parse(File.ReadAllText(home.Path("wizard.json.bak")));
            Assert.Equal("developer", doc.RootElement.GetProperty("profile").GetString());
            Assert.NotEqual("", backup);
        }
    }
}
