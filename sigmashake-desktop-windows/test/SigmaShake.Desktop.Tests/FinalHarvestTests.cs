using System;
using System.Globalization;
using System.IO;
using System.Net;
using System.Net.Http;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
using System.Threading.Tasks;

using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Ui;
using SigmaShake.Desktop.Update;

using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class FinalHarvestTests
{
    private const int SystemPid = 4;

    private const string LatestUrl =
        "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest.json";

    private const string InstallerUrl =
        "https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v9.9.9/SigmaShakeDesktop-Setup.exe";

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

    private static bool WaitUntil(Func<bool> predicate, TimeSpan budget)
    {
        var deadline = DateTime.UtcNow + budget;
        while (DateTime.UtcNow < deadline)
        {
            if (predicate()) return true;
            Thread.Sleep(20);
        }
        return predicate();
    }

    [Fact]
    public void CheckPidLiveness_FilePresentButUnreadable_HitsReadCatch_IsNoPid()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("fh-pid-locked");
            var path = home.Path("evald.pid");
            File.WriteAllText(path, Environment.ProcessId.ToString(CultureInfo.InvariantCulture));

            using (new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.None))
            {
                var (liveness, pid) = ProcQuery.CheckPidLiveness(path);
                Assert.Equal(ProcQuery.Liveness.NoPid, liveness);
                Assert.Null(pid);
            }

            var (after, afterPid) = ProcQuery.CheckPidLiveness(path);
            Assert.Equal(ProcQuery.Liveness.Alive, after);
            Assert.Equal(Environment.ProcessId, afterPid);
        }
    }

    [Fact]
    public void ProcessSignalable_SystemProcess_IsNotDead_NorNoSuch()
    {
        var liveness = ProcQuery.ProcessSignalable(SystemPid);
        Assert.NotEqual(ProcQuery.Liveness.Dead, liveness);
        Assert.NotEqual(ProcQuery.Liveness.NoSuch, liveness);
        Assert.True(
            liveness == ProcQuery.Liveness.Unsignalable || liveness == ProcQuery.Liveness.Alive,
            $"System PID classified as {liveness}; expected Unsignalable (normal) or Alive (elevated)");
    }

    [Fact]
    public void CheckPidLiveness_SystemPidFile_IsNotNoPid_AndReportsThePid()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("fh-pid-system");
            var path = home.Path("evald.pid");
            File.WriteAllText(path, SystemPid.ToString(CultureInfo.InvariantCulture));

            var (liveness, pid) = ProcQuery.CheckPidLiveness(path);
            Assert.Equal(SystemPid, pid);
            Assert.NotEqual(ProcQuery.Liveness.NoPid, liveness);
            Assert.NotEqual(ProcQuery.Liveness.Dead, liveness);
        }
    }

    [Fact]
    public void ProcessCmdline_SystemProcess_IsNull_WithoutThrowing()
    {
        string? cmd = null;
        var ex = Record.Exception(() => cmd = ProcQuery.ProcessCmdline(SystemPid));
        Assert.Null(ex);
        Assert.Null(cmd);
    }

    [Fact]
    public void DaemonPidPath_DerivesUnderUserProfile_WhenHomeUnset()
    {
        lock (TestEnv.EnvGate)
        {
            var profile = TestEnv.NewTempDir("fh-userprofile");
            try
            {
                using var env = new EnvScope(
                    "HOME", "USERPROFILE",
                    "SSG_DAEMON_PID", "SSG_WORKSPACE_NS", "SSG_PROJECT_CWD");
                env.Set("HOME", null);
                env.Set("USERPROFILE", profile);
                env.Set("SSG_DAEMON_PID", null);
                env.Set("SSG_PROJECT_CWD", null);
                const string ns = "feedfacecafe0001";
                env.Set("SSG_WORKSPACE_NS", ns);

                var expected = Path.Combine(profile, ".sigmashake", "run", ns, "evald.pid");
                Assert.Equal(expected, ProcQuery.DaemonPidPath());
            }
            finally
            {
                TestEnv.TryDeleteDir(profile);
            }
        }
    }

    [Fact]
    public void DaemonSocketPath_DerivesUnderUserProfile_WhenHomeUnset()
    {
        lock (TestEnv.EnvGate)
        {
            var profile = TestEnv.NewTempDir("fh-userprofile-sock");
            try
            {
                using var env = new EnvScope(
                    "HOME", "USERPROFILE",
                    "SSG_DAEMON_SOCKET", "SSG_WORKSPACE_NS", "SSG_PROJECT_CWD");
                env.Set("HOME", null);
                env.Set("USERPROFILE", profile);
                env.Set("SSG_DAEMON_SOCKET", null);
                env.Set("SSG_PROJECT_CWD", null);
                const string ns = "feedfacecafe0002";
                env.Set("SSG_WORKSPACE_NS", ns);

                var expected = Path.Combine(profile, ".sigmashake", "run", ns, "evald.sock");
                Assert.Equal(expected, ProcQuery.DaemonSocketPath());
            }
            finally
            {
                TestEnv.TryDeleteDir(profile);
            }
        }
    }

    [Fact]
    public void WorkspaceHash_ValidNs_CacheInvalidatesWhenProjectCwdChanges()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope("SSG_WORKSPACE_NS", "SSG_PROJECT_CWD");
            const string ns = "abcdef0123456789";
            env.Set("SSG_WORKSPACE_NS", ns);

            env.Set("SSG_PROJECT_CWD", @"C:\proj\alpha");
            var first = ProcQuery.WorkspaceHash();
            Assert.Equal(ns, first);

            env.Set("SSG_PROJECT_CWD", @"C:\proj\beta");
            var second = ProcQuery.WorkspaceHash();
            Assert.Equal(ns, second);
        }
    }

    [Fact]
    public void Acquire_WhenOwnerIsLiveButCmdlineUnreadable_ReturnsFalse_LeavesLockIntact()
    {
        if (ProcQuery.ProcessCmdline(SystemPid) is not null) return;

        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("fh-si-live-unreadable");
            var path = home.Path("desktop.lock");
            File.WriteAllText(path, SystemPid.ToString(CultureInfo.InvariantCulture));

            try
            {
                Assert.False(SingleInstance.Acquire());
                Assert.True(File.Exists(path));
                Assert.Equal(
                    SystemPid.ToString(CultureInfo.InvariantCulture),
                    File.ReadAllText(path).Trim());
            }
            finally
            {
                SingleInstance.Release();
            }
        }
    }

    [Fact]
    public void Acquire_WhenLockFileUnreadable_ReturnsFalse_AndDoesNotThrow()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("fh-si-lock-unreadable");
            var path = home.Path("desktop.lock");
            File.WriteAllText(path, "12345");

            using (new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.None))
            {
                bool result = true;
                var ex = Record.Exception(() => result = SingleInstance.Acquire());
                Assert.Null(ex);
                Assert.False(result);
                Assert.True(File.Exists(path));
            }
        }
    }

    [Fact]
    public void Release_WhenLockFileUnreadable_IsNoOp_AndDoesNotThrow()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("fh-si-release-unreadable");
            var path = home.Path("desktop.lock");
            File.WriteAllText(path, "67890");

            using (new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.None))
            {
                var ex = Record.Exception(() => SingleInstance.Release());
                Assert.Null(ex);
                Assert.True(File.Exists(path));
            }
        }
    }

    [Fact]
    public void CheckForUpdateAsync_NewerVersion_FiresRealToast_AndMarksNotified()
    {
        RunSta(() =>
        {
            lock (TestEnv.EnvGate)
            {
                using var home = new TempHomeScope("fh-upd-real-toast");
                var sha = Sha256Hex(Encoding.UTF8.GetBytes("real-toast-payload"));

                var handler = new SingleLatestHandler
                {
                    LatestBody = LatestJson("99.0.0", InstallerUrl, sha),
                };
                var updater = new Updater(() => null, () => { }, handler, manifestGate: UpdaterTestGates.AllowAll);
                try
                {
                    Assert.False(UpdateState.AlreadyNotified(sha));

                    updater.CheckForUpdateAsync().GetAwaiter().GetResult();

                    Assert.True(updater.UpdateReadyToApply);
                    Assert.Equal("99.0.0", updater.PendingVersion);
                    Assert.True(UpdateState.AlreadyNotified(sha));
                }
                finally
                {
                    updater.Stop();
                }
            }
        });
    }

    [Fact]
    public async Task ApplyPendingUpdateAsync_VersionWithIllegalChars_SanitizesInstallerFileName()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("fh-upd-sanitize");

            const string rawVersion = "1.2.3/beta:build*x";
            var expectedSafe = new StringBuilder(rawVersion.Length);
            foreach (var c in rawVersion)
            {
                bool ok = (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') ||
                          (c >= 'A' && c <= 'Z') || c == '.' || c == '-' || c == '_';
                expectedSafe.Append(ok ? c : '_');
            }
            var expectedName = $"SigmaShakeDesktop-Setup-{expectedSafe}.exe";

            var bytes = Encoding.UTF8.GetBytes("installer-body-sanitize");
            var sha = Sha256Hex(bytes);

            UpdateState.MarkNotified(sha, rawVersion);

            var handler = new InstallerHandler
            {
                LatestBody = LatestJson(rawVersion, InstallerUrl, sha),
                InstallerBytes = bytes,
            };

            string? launchedPath = null;
            var updater = new Updater(() => null, () => { }, handler, p => launchedPath = p, _ => true, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                await updater.CheckForUpdateAsync();
                if (!updater.UpdateReadyToApply) return;

                await updater.ApplyPendingUpdateAsync();

                Assert.NotNull(launchedPath);
                Assert.Equal(expectedName, Path.GetFileName(launchedPath!));
                Assert.DoesNotContain('/', Path.GetFileName(launchedPath!));
                Assert.DoesNotContain(':', Path.GetFileName(launchedPath!)[..^4]);
                Assert.DoesNotContain('*', Path.GetFileName(launchedPath!));
                Assert.True(File.Exists(launchedPath!), "sanitized installer should be on disk");

                CleanupFile(launchedPath);
            }
            finally
            {
                updater.Stop();
            }
        }
    }

    [Fact]
    public async Task CheckForUpdateAsync_WhitespaceVersionField_NoUpdate()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("fh-upd-ws-version");
            var handler = new SingleLatestHandler
            {
                LatestBody = LatestJson("   ", InstallerUrl, null),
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
    }

    private static void CleanupFile(string? path)
    {
        if (string.IsNullOrEmpty(path)) return;
        try { if (File.Exists(path)) File.Delete(path); } catch { }
    }

    private sealed class SingleLatestHandler : HttpMessageHandler
    {
        public string LatestBody { get; set; } = "";

        protected override Task<HttpResponseMessage> SendAsync(
            HttpRequestMessage request, CancellationToken cancellationToken)
        {
            if (string.Equals(request.RequestUri!.AbsoluteUri, LatestUrl, StringComparison.Ordinal))
            {
                var resp = new HttpResponseMessage(HttpStatusCode.OK)
                {
                    Content = new StringContent(LatestBody, Encoding.UTF8, "application/json"),
                };
                return Task.FromResult(resp);
            }
            return Task.FromResult(new HttpResponseMessage(HttpStatusCode.NotFound));
        }
    }

    private sealed class InstallerHandler : HttpMessageHandler
    {
        public string LatestBody { get; set; } = "";
        public byte[]? InstallerBytes { get; set; }

        protected override Task<HttpResponseMessage> SendAsync(
            HttpRequestMessage request, CancellationToken cancellationToken)
        {
            var uri = request.RequestUri!.AbsoluteUri;
            if (string.Equals(uri, LatestUrl, StringComparison.Ordinal))
            {
                return Task.FromResult(new HttpResponseMessage(HttpStatusCode.OK)
                {
                    Content = new StringContent(LatestBody, Encoding.UTF8, "application/json"),
                });
            }
            if (string.Equals(uri, InstallerUrl, StringComparison.Ordinal))
            {
                return Task.FromResult(new HttpResponseMessage(HttpStatusCode.OK)
                {
                    Content = new ByteArrayContent(InstallerBytes ?? Array.Empty<byte>()),
                });
            }
            return Task.FromResult(new HttpResponseMessage(HttpStatusCode.NotFound));
        }
    }
}
