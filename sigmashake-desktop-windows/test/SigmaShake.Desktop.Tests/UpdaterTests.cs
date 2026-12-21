using System;
using System.Collections.Concurrent;
using System.IO;
using System.Net;
using System.Net.Http;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Update;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class UpdaterTests
{
    private const string LatestUrl =
        "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest.json";

    private const string InstallerUrl =
        "https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v9.9.9/SigmaShakeDesktop-Setup.exe";

    private sealed class FakeHandler : HttpMessageHandler
    {
        public HttpStatusCode LatestStatus { get; set; } = HttpStatusCode.OK;
        public string? LatestBody { get; set; }

        public HttpStatusCode InstallerStatus { get; set; } = HttpStatusCode.OK;
        public byte[]? InstallerBytes { get; set; }

        public ConcurrentQueue<(string Url, string Body)> NotifyCalls { get; } = new();

        protected override async Task<HttpResponseMessage> SendAsync(
            HttpRequestMessage request, CancellationToken cancellationToken)
        {
            var uri = request.RequestUri!.AbsoluteUri;
            var path = request.RequestUri!.AbsolutePath;

            if (path.EndsWith("/api/notify-desktop-update", StringComparison.Ordinal))
            {
                var body = request.Content is null
                    ? ""
                    : await request.Content.ReadAsStringAsync(cancellationToken).ConfigureAwait(false);
                NotifyCalls.Enqueue((uri, body));
                return new HttpResponseMessage(HttpStatusCode.OK);
            }

            if (string.Equals(uri, LatestUrl, StringComparison.Ordinal))
            {
                var resp = new HttpResponseMessage(LatestStatus);
                if (LatestStatus == HttpStatusCode.OK)
                {
                    resp.Content = new StringContent(LatestBody ?? "", Encoding.UTF8, "application/json");
                }
                return resp;
            }

            if (string.Equals(uri, InstallerUrl, StringComparison.Ordinal))
            {
                var resp = new HttpResponseMessage(InstallerStatus);
                if (InstallerStatus == HttpStatusCode.OK)
                {
                    resp.Content = new ByteArrayContent(InstallerBytes ?? Array.Empty<byte>());
                }
                return resp;
            }

            return new HttpResponseMessage(HttpStatusCode.NotFound);
        }
    }

    private static string Sha256Hex(byte[] data) =>
        Convert.ToHexString(SHA256.HashData(data)).ToLowerInvariant();

    private static string LatestJson(string version, string? url, string? sha256)
    {
        var sb = new StringBuilder();
        sb.Append('{');
        sb.Append($"\"version\":\"{version}\"");
        if (url != null) sb.Append($",\"url\":\"{url}\"");
        if (sha256 != null) sb.Append($",\"sha256\":\"{sha256}\"");
        sb.Append('}');
        return sb.ToString();
    }

    [Theory]
    [InlineData("1.2.4", "1.2.3", true)]
    [InlineData("1.3.0", "1.2.9", true)]
    [InlineData("2.0.0", "1.9.9", true)]
    [InlineData("0.1.10", "0.1.9", true)]
    [InlineData("0.29.153", "0.29.126", true)]
    [InlineData("0.29.154", "0.29.153", true)]
    [InlineData("0.29.126", "0.29.153", false)]
    [InlineData("1.2.3", "1.2.3", false)]
    [InlineData("1.2.3", "1.2.4", false)]
    [InlineData("0.1.9", "0.1.10", false)]
    [InlineData("v1.0.1", "1.0.0", true)]
    [InlineData("V2.0.0", "v2.0.0", false)]
    [InlineData("1.2.3-rc.1", "1.2.3", false)]
    [InlineData("1.2.3", "1.2.3-rc.1", false)]
    [InlineData("1.2.4+abc", "1.2.3", true)]
    [InlineData("not-a-version", "0.0.1", false)]
    [InlineData("1.0.0", "garbage", true)]
    [InlineData("", "", false)]
    public void IsNewer_MatrixMatchesSemverContract(string candidate, string current, bool expected)
    {
        Assert.Equal(expected, Updater.IsNewer(candidate, current));
    }

    [Fact]
    public void IsNewer_SsgPatchVersions_NumericNotLexicographic()
    {
        Assert.True(Updater.IsNewer("0.29.153", "0.29.126"));

        Assert.False(Updater.IsNewer("0.29.126", "0.29.153"));

        Assert.True(Updater.IsNewer("0.29.10", "0.29.9"));
        Assert.False(Updater.IsNewer("0.29.9", "0.29.10"));

        Assert.True(Updater.IsNewer("0.1.114", "0.1.113"));
        Assert.False(Updater.IsNewer("0.1.113", "0.1.114"));
    }

    [Theory]
    [InlineData("1.2.3", 1, 2, 3)]
    [InlineData("v0.1.10", 0, 1, 10)]
    [InlineData("2.5", 2, 5, 0)]
    [InlineData("7", 7, 0, 0)]
    [InlineData("1.2.3-rc.1", 1, 2, 3)]
    [InlineData("1.2.3+build9", 1, 2, 3)]
    [InlineData("garbage", 0, 0, 0)]
    [InlineData("", 0, 0, 0)]
    [InlineData("   ", 0, 0, 0)]
    [InlineData("-1.-2.-3", 0, 0, 0)]
    public void ParseSemver_ParsesAndClamps(string version, int major, int minor, int patch)
    {
        var (maj, min, pat) = Updater.ParseSemver(version);
        Assert.Equal((major, minor, patch), (maj, min, pat));
    }

    [Fact]
    public async Task CheckForUpdateAsync_404_NoPendingUpdate_NoThrow()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-404");
            var handler = new FakeHandler { LatestStatus = HttpStatusCode.NotFound };
            var updater = new Updater(() => null, () => { }, handler, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                await updater.CheckForUpdateAsync();

                Assert.False(updater.UpdateReadyToApply);
                Assert.Null(updater.PendingVersion);
            }
            finally
            {
                updater.Stop();
            }
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task CheckForUpdateAsync_OlderVersion_NotReady()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-older");
            var handler = new FakeHandler
            {
                LatestStatus = HttpStatusCode.OK,
                LatestBody = LatestJson("0.0.0", InstallerUrl, null),
            };
            var updater = new Updater(() => null, () => { }, handler, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                await updater.CheckForUpdateAsync();
                Assert.False(updater.UpdateReadyToApply);
                Assert.Null(updater.PendingVersion);
            }
            finally
            {
                updater.Stop();
            }
        }

        await Task.CompletedTask;
    }

    [Theory]
    [InlineData("https://evil.example/sigmashakeinc/sigmashake/releases/download/desktop-windows-v9.9.9/SigmaShakeDesktop-Setup.exe")]
    [InlineData("http://github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v9.9.9/SigmaShakeDesktop-Setup.exe")]
    [InlineData("https://github.com/other/sigmashake/releases/download/desktop-windows-v9.9.9/SigmaShakeDesktop-Setup.exe")]
    [InlineData("file:///C:/Windows/System32/calc.exe")]
    public async Task CheckForUpdateAsync_InstallerUrlOutsidePinnedHost_NotReady(string offHostUrl)
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-offhost");
            var handler = new FakeHandler
            {
                LatestStatus = HttpStatusCode.OK,
                LatestBody = LatestJson("99.0.0", offHostUrl, new string('a', 64)),
            };
            var updater = new Updater(() => null, () => { }, handler, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                await updater.CheckForUpdateAsync();
                Assert.False(updater.UpdateReadyToApply);
                Assert.Null(updater.PendingVersion);
            }
            finally
            {
                updater.Stop();
            }
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task CheckForUpdateAsync_MissingUrl_NotReady()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-nourl");
            var handler = new FakeHandler
            {
                LatestStatus = HttpStatusCode.OK,
                LatestBody = LatestJson("99.0.0", null, null),
            };
            var updater = new Updater(() => null, () => { }, handler, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                await updater.CheckForUpdateAsync();
                Assert.False(updater.UpdateReadyToApply);
            }
            finally
            {
                updater.Stop();
            }
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task CheckForUpdateAsync_EmptyBody_NotReady()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-emptybody");
            var handler = new FakeHandler
            {
                LatestStatus = HttpStatusCode.OK,
                LatestBody = "   ",
            };
            var updater = new Updater(() => null, () => { }, handler, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                await updater.CheckForUpdateAsync();
                Assert.False(updater.UpdateReadyToApply);
            }
            finally
            {
                updater.Stop();
            }
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task CheckForUpdateAsync_NewerVersion_MarksReady_FiresCallback_AndNotifies()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-newer");

            var sha = Sha256Hex(Encoding.UTF8.GetBytes("installer-payload"));
            var handler = new FakeHandler
            {
                LatestStatus = HttpStatusCode.OK,
                LatestBody = LatestJson("99.0.0", InstallerUrl, sha),
            };

            UpdateState.MarkNotified(sha, "99.0.0");

            var callbackFired = 0;
            var updater = new Updater(() => 5599, () => Interlocked.Increment(ref callbackFired), handler, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                await updater.CheckForUpdateAsync();

                Assert.True(updater.UpdateReadyToApply);
                Assert.Equal("99.0.0", updater.PendingVersion);
                Assert.Equal(1, callbackFired);

                WaitUntil(() => !handler.NotifyCalls.IsEmpty, TimeSpan.FromSeconds(2));
                Assert.True(handler.NotifyCalls.TryDequeue(out var call));
                Assert.Contains("/api/notify-desktop-update", call.Url);
                Assert.Contains("\"hash\":", call.Body);
                Assert.Contains(sha, call.Body);
                Assert.Contains("99.0.0", call.Body);
            }
            finally
            {
                updater.Stop();
            }
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task CheckForUpdateAsync_NewerVersion_NoDashboardPort_SkipsNotify()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-newer-noport");
            var sha = Sha256Hex(Encoding.UTF8.GetBytes("payload-2"));
            var handler = new FakeHandler
            {
                LatestStatus = HttpStatusCode.OK,
                LatestBody = LatestJson("99.0.0", InstallerUrl, sha),
            };
            UpdateState.MarkNotified(sha, "99.0.0");

            var updater = new Updater(() => null, () => { }, handler, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                await updater.CheckForUpdateAsync();

                Assert.True(updater.UpdateReadyToApply);
                WaitUntil(() => false, TimeSpan.FromMilliseconds(300));
                Assert.True(handler.NotifyCalls.IsEmpty);
            }
            finally
            {
                updater.Stop();
            }
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task CheckForUpdateAsync_NewerVersion_NoSha_FallsBackToVersionHash_Ready()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-nosha");
            var handler = new FakeHandler
            {
                LatestStatus = HttpStatusCode.OK,
                LatestBody = LatestJson("99.0.0", InstallerUrl, null),
            };
            UpdateState.MarkNotified("99.0.0", "99.0.0");

            var ready = false;
            var updater = new Updater(() => null, () => ready = true, handler, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                await updater.CheckForUpdateAsync();
                Assert.True(updater.UpdateReadyToApply);
                Assert.True(ready);
                Assert.Equal("99.0.0", updater.PendingVersion);
            }
            finally
            {
                updater.Stop();
            }
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task CheckForUpdateAsync_SecondCallSameVersion_StaysReady_OnlyOneTrayRefresh()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-idempotent");
            var sha = Sha256Hex(Encoding.UTF8.GetBytes("payload-3"));
            var handler = new FakeHandler
            {
                LatestStatus = HttpStatusCode.OK,
                LatestBody = LatestJson("99.0.0", InstallerUrl, sha),
            };
            UpdateState.MarkNotified(sha, "99.0.0");

            var refreshes = 0;
            var updater = new Updater(() => null, () => Interlocked.Increment(ref refreshes), handler, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                await updater.CheckForUpdateAsync();
                await updater.CheckForUpdateAsync();

                Assert.True(updater.UpdateReadyToApply);
                Assert.Equal(1, refreshes);
            }
            finally
            {
                updater.Stop();
            }
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task CheckForUpdateAsync_TrayCallbackThrows_IsSwallowed_StillReady()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-callbackthrows");
            var sha = Sha256Hex(Encoding.UTF8.GetBytes("payload-4"));
            var handler = new FakeHandler
            {
                LatestStatus = HttpStatusCode.OK,
                LatestBody = LatestJson("99.0.0", InstallerUrl, sha),
            };
            UpdateState.MarkNotified(sha, "99.0.0");

            var updater = new Updater(() => null, () => throw new InvalidOperationException("boom"), handler, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                await updater.CheckForUpdateAsync();
                Assert.True(updater.UpdateReadyToApply);
            }
            finally
            {
                updater.Stop();
            }
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task ApplyPendingUpdateAsync_NoPendingUpdate_Bails_NoLaunch()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-apply-nopending");
            var handler = new FakeHandler();
            var launched = 0;
            var updater = new Updater(() => null, () => { }, handler, _ => Interlocked.Increment(ref launched), manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                await updater.ApplyPendingUpdateAsync();
                Assert.Equal(0, launched);
            }
            finally
            {
                updater.Stop();
            }
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task ApplyPendingUpdateAsync_ShaMatch_LaunchesInstaller_AndRaisesQuit()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-apply-shamatch");

            var bytes = Encoding.UTF8.GetBytes("genuine-installer-bytes-xyz");
            var sha = Sha256Hex(bytes);
            var handler = new FakeHandler
            {
                LatestStatus = HttpStatusCode.OK,
                LatestBody = LatestJson("99.0.0", InstallerUrl, sha),
                InstallerBytes = bytes,
            };
            UpdateState.MarkNotified(sha, "99.0.0");

            string? launchedPath = null;
            var quitRaised = 0;
            var updater = new Updater(() => null, () => { }, handler, p => launchedPath = p, _ => true, manifestGate: UpdaterTestGates.AllowAll);
            updater.QuitRequested += () => Interlocked.Increment(ref quitRaised);
            try
            {
                await updater.CheckForUpdateAsync();
                Assert.True(updater.UpdateReadyToApply);

                await updater.ApplyPendingUpdateAsync();

                Assert.NotNull(launchedPath);
                Assert.EndsWith(".exe", launchedPath);
                Assert.True(File.Exists(launchedPath!), "downloaded installer should be on disk");
                Assert.Contains("99.0.0", launchedPath!);
                Assert.Equal(1, quitRaised);

                CleanupInstaller(launchedPath);
            }
            finally
            {
                updater.Stop();
            }
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task ApplyPendingUpdateAsync_ShaMismatch_RefusesLaunch_NoQuit()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-apply-shamismatch");

            var advertised = Sha256Hex(Encoding.UTF8.GetBytes("the-expected-bytes"));
            var servedBytes = Encoding.UTF8.GetBytes("TAMPERED-bytes");
            var handler = new FakeHandler
            {
                LatestStatus = HttpStatusCode.OK,
                LatestBody = LatestJson("99.0.0", InstallerUrl, advertised),
                InstallerBytes = servedBytes,
            };
            UpdateState.MarkNotified(advertised, "99.0.0");

            var launched = 0;
            var quitRaised = 0;
            var updater = new Updater(() => null, () => { }, handler, _ => Interlocked.Increment(ref launched), manifestGate: UpdaterTestGates.AllowAll);
            updater.QuitRequested += () => Interlocked.Increment(ref quitRaised);
            try
            {
                await updater.CheckForUpdateAsync();
                await updater.ApplyPendingUpdateAsync();

                Assert.Equal(0, launched);
                Assert.Equal(0, quitRaised);
            }
            finally
            {
                updater.Stop();
            }
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task ApplyPendingUpdateAsync_ShaMismatch_WritesAnUpdateVerifyFailedEvent()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-apply-secevent");

            var advertised = Sha256Hex(Encoding.UTF8.GetBytes("the-expected-bytes"));
            var handler = new FakeHandler
            {
                LatestStatus = HttpStatusCode.OK,
                LatestBody = LatestJson("99.0.0", InstallerUrl, advertised),
                InstallerBytes = Encoding.UTF8.GetBytes("TAMPERED-bytes"),
            };
            UpdateState.MarkNotified(advertised, "99.0.0");

            var updater = new Updater(() => null, () => { }, handler, _ => { }, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                await updater.CheckForUpdateAsync();
                await updater.ApplyPendingUpdateAsync();

                string text = TestEnv.ReadAllTextShared(SigmaShake.Desktop.Core.Logging.LogFilePathForToday());
                var line = Assert.Single(text.Split('\n'),
                    l => l.Contains("SECEVENT ") && l.Contains("\"update_verify_failed\""));
                Assert.Contains("\"severity\":\"high\"", line);
                Assert.Contains("\"reason\":\"sha256_mismatch\"", line);
            }
            finally
            {
                updater.Stop();
            }
        }
    }

    [Fact]
    public async Task ApplyPendingUpdateAsync_NoPublishedSha_RefusesLaunch_NoQuit()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-apply-nosha");

            var handler = new FakeHandler
            {
                LatestStatus = HttpStatusCode.OK,
                LatestBody = LatestJson("99.0.0", InstallerUrl, null),
                InstallerBytes = Encoding.UTF8.GetBytes("unverifiable-bytes"),
            };
            UpdateState.MarkNotified("99.0.0", "99.0.0");

            var launched = 0;
            var quitRaised = 0;
            var updater = new Updater(() => null, () => { }, handler, _ => Interlocked.Increment(ref launched), manifestGate: UpdaterTestGates.AllowAll);
            updater.QuitRequested += () => Interlocked.Increment(ref quitRaised);
            try
            {
                await updater.CheckForUpdateAsync();
                Assert.True(updater.UpdateReadyToApply);

                await updater.ApplyPendingUpdateAsync();

                Assert.Equal(0, launched);
                Assert.Equal(0, quitRaised);
                var downloaded = Path.Combine(
                    Path.GetTempPath(), "SigmaShakeDesktopUpdate", "SigmaShakeDesktop-Setup-99.0.0.exe");
                Assert.False(File.Exists(downloaded), "unverifiable installer must not be left on disk");
            }
            finally
            {
                updater.Stop();
            }
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task ApplyPendingUpdateAsync_UnsignedPe_RefusesLaunch_NoQuit()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-apply-unsigned");

            var bytes = TestEnv.BuildPe(0x10b, 2);
            var sha = Sha256Hex(bytes);
            var handler = new FakeHandler
            {
                LatestStatus = HttpStatusCode.OK,
                LatestBody = LatestJson("99.0.0", InstallerUrl, sha),
                InstallerBytes = bytes,
            };
            UpdateState.MarkNotified(sha, "99.0.0");

            var launched = 0;
            var quitRaised = 0;
            var updater = new Updater(() => null, () => { }, handler, _ => Interlocked.Increment(ref launched), manifestGate: UpdaterTestGates.AllowAll);
            updater.QuitRequested += () => Interlocked.Increment(ref quitRaised);
            try
            {
                await updater.CheckForUpdateAsync();
                Assert.True(updater.UpdateReadyToApply);

                await updater.ApplyPendingUpdateAsync();

                Assert.Equal(0, launched);
                Assert.Equal(0, quitRaised);
                var downloaded = Path.Combine(
                    Path.GetTempPath(), "SigmaShakeDesktopUpdate", "SigmaShakeDesktop-Setup-99.0.0.exe");
                Assert.False(File.Exists(downloaded), "unsigned installer must not be left on disk");
            }
            finally
            {
                updater.Stop();
            }
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task ApplyPendingUpdateAsync_DownloadFails_DoesNotLaunchOrQuit()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-apply-dlfail");

            var sha = Sha256Hex(Encoding.UTF8.GetBytes("never-served"));
            var handler = new FakeHandler
            {
                LatestStatus = HttpStatusCode.OK,
                LatestBody = LatestJson("99.0.0", InstallerUrl, sha),
                InstallerStatus = HttpStatusCode.InternalServerError,
            };
            UpdateState.MarkNotified(sha, "99.0.0");

            var launched = 0;
            var quitRaised = 0;
            var updater = new Updater(() => null, () => { }, handler, _ => Interlocked.Increment(ref launched), manifestGate: UpdaterTestGates.AllowAll);
            updater.QuitRequested += () => Interlocked.Increment(ref quitRaised);
            try
            {
                await updater.CheckForUpdateAsync();
                await updater.ApplyPendingUpdateAsync();

                Assert.Equal(0, launched);
                Assert.Equal(0, quitRaised);
            }
            finally
            {
                updater.Stop();
            }
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task ApplyPendingUpdateAsync_LauncherThrows_DoesNotRaiseQuit()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-apply-launchthrows");

            var bytes = Encoding.UTF8.GetBytes("ok-installer");
            var sha = Sha256Hex(bytes);
            var handler = new FakeHandler
            {
                LatestStatus = HttpStatusCode.OK,
                LatestBody = LatestJson("99.0.0", InstallerUrl, sha),
                InstallerBytes = bytes,
            };
            UpdateState.MarkNotified(sha, "99.0.0");

            string? attemptedPath = null;
            var quitRaised = 0;
            var updater = new Updater(() => null, () => { }, handler, p =>
            {
                attemptedPath = p;
                throw new InvalidOperationException("ShellExecute denied");
            }, _ => true, manifestGate: UpdaterTestGates.AllowAll);
            updater.QuitRequested += () => Interlocked.Increment(ref quitRaised);
            try
            {
                await updater.CheckForUpdateAsync();
                await updater.ApplyPendingUpdateAsync();

                Assert.NotNull(attemptedPath);
                Assert.Equal(0, quitRaised);
                CleanupInstaller(attemptedPath);
            }
            finally
            {
                updater.Stop();
            }
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task Stop_IsIdempotent()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("upd-stop-idempotent");
            var updater = new Updater(() => null, () => { }, new FakeHandler(), manifestGate: UpdaterTestGates.AllowAll);
            updater.Stop();
            updater.Stop();
        }

        await Task.CompletedTask;
    }

    [Fact]
    public void Ctor_NullDashboardPort_Throws()
    {
        Assert.Throws<ArgumentNullException>(() => new Updater(null!, () => { }));
    }

    [Fact]
    public void Ctor_NullCallback_Throws()
    {
        Assert.Throws<ArgumentNullException>(() => new Updater(() => null, null!));
    }

    private static void CleanupInstaller(string? path)
    {
        if (string.IsNullOrEmpty(path)) return;
        try { if (File.Exists(path)) File.Delete(path); } catch { }
    }

    private static void WaitUntil(Func<bool> predicate, TimeSpan budget)
    {
        var deadline = DateTime.UtcNow + budget;
        while (DateTime.UtcNow < deadline)
        {
            if (predicate()) return;
            Thread.Sleep(20);
        }
    }
}
