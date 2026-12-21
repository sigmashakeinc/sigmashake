using System;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Net;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using SigmaShake.Desktop.Daemon;
using Xunit;

namespace SigmaShake.Desktop.Tests;

[Collection("DaemonPorts")]
public sealed class DaemonManagerTests
{
    private static int SelfPid => Environment.ProcessId;

    private static string SelfPidStr =>
        SelfPid.ToString(CultureInfo.InvariantCulture);

    private static int DeadChildPid()
    {
        var psi = new ProcessStartInfo("cmd.exe", "/c exit 0")
        {
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
        };
        int pid;
        using (var p = Process.Start(psi)!)
        {
            pid = p.Id;
            p.WaitForExit(5_000);
        }
        for (int i = 0; i < 100 && ProcQuery.ProcessSignalable(pid) != ProcQuery.Liveness.Dead; i++)
            Thread.Sleep(20);
        return pid;
    }

    [Fact]
    public void ReapStaleServe_NoPidFile_IsAbsent()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("dm-serve-absent");
            var result = DaemonManager.ReapStaleServe();
            Assert.Equal(DaemonManager.ReapStatus.Absent, result.Status);
            Assert.Contains("no serve PID file", result.Detail);
        }
    }

    [Fact]
    public void ReapStaleServe_DeadPid_IsCleanedDead_AndRemovesFile()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("dm-serve-dead");
            var path = home.Path("servd.pid");
            File.WriteAllText(
                path,
                DeadChildPid().ToString(CultureInfo.InvariantCulture));
            Assert.True(File.Exists(path));

            var result = DaemonManager.ReapStaleServe();
            Assert.Equal(DaemonManager.ReapStatus.CleanedDead, result.Status);
            Assert.Contains("reaped dead serve PID=", result.Detail);
            Assert.False(File.Exists(path));
        }
    }

    [Fact]
    public void ReapStaleServe_CurrentPidFreshMtime_IsLive_AndKeepsFile()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("dm-serve-live");
            var path = home.Path("servd.pid");
            File.WriteAllText(path, SelfPidStr);
            File.SetLastWriteTimeUtc(path, DateTime.UtcNow);

            var result = DaemonManager.ReapStaleServe();
            Assert.Equal(DaemonManager.ReapStatus.Live, result.Status);
            Assert.Contains($"live serve PID={SelfPid}", result.Detail);
            Assert.True(File.Exists(path));
        }
    }

    [Fact]
    public void ReapStaleServe_CurrentPidAncientMtime_IsCleanedDead_PidReused()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("dm-serve-reused");
            var path = home.Path("servd.pid");
            File.WriteAllText(path, SelfPidStr);
            File.SetLastWriteTimeUtc(path, new DateTime(2000, 1, 1, 0, 0, 0, DateTimeKind.Utc));

            var result = DaemonManager.ReapStaleServe();
            Assert.Equal(DaemonManager.ReapStatus.CleanedDead, result.Status);
            Assert.Contains("reaped PID-reused serve PID=", result.Detail);
            Assert.Contains("holder newer than pidfile", result.Detail);
            Assert.False(File.Exists(path));
        }
    }

    [Fact]
    public void ReapStaleDaemon_NoPidFile_IsAbsent()
    {
        lock (TestEnv.EnvGate)
        {
            var dir = TestEnv.NewTempDir("dm-daemon-absent");
            try
            {
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                var pid = Path.Combine(dir, "evald.pid");
                var sock = Path.Combine(dir, "evald.sock");
                env.Set("SSG_DAEMON_PID", pid);
                env.Set("SSG_DAEMON_SOCKET", sock);

                var result = DaemonManager.ReapStaleDaemon();
                Assert.Equal(DaemonManager.ReapStatus.Absent, result.Status);
                Assert.Contains("no stale socket", result.Detail);
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void ReapStaleDaemon_DeadPid_IsCleanedDead_AndRemovesFiles()
    {
        lock (TestEnv.EnvGate)
        {
            var dir = TestEnv.NewTempDir("dm-daemon-dead");
            try
            {
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                var pidPath = Path.Combine(dir, "evald.pid");
                var sockPath = Path.Combine(dir, "evald.sock");
                env.Set("SSG_DAEMON_PID", pidPath);
                env.Set("SSG_DAEMON_SOCKET", sockPath);

                File.WriteAllText(
                    pidPath,
                    DeadChildPid().ToString(CultureInfo.InvariantCulture));
                File.WriteAllText(sockPath, "");
                Assert.True(File.Exists(pidPath));

                var result = DaemonManager.ReapStaleDaemon();
                Assert.Equal(DaemonManager.ReapStatus.CleanedDead, result.Status);
                Assert.Contains("reaped dead daemon PID=", result.Detail);
                Assert.False(File.Exists(pidPath));
                Assert.False(File.Exists(sockPath));
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void ReapStaleDaemon_CurrentPidFresh_NonDaemonCmdline_IsLive_SocketNeverUnlinked()
    {
        lock (TestEnv.EnvGate)
        {
            var dir = TestEnv.NewTempDir("dm-daemon-live");
            try
            {
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                var pidPath = Path.Combine(dir, "evald.pid");
                var sockPath = Path.Combine(dir, "evald.sock");
                env.Set("SSG_DAEMON_PID", pidPath);
                env.Set("SSG_DAEMON_SOCKET", sockPath);

                File.WriteAllText(pidPath, SelfPidStr);
                File.SetLastWriteTimeUtc(pidPath, DateTime.UtcNow);
                File.WriteAllText(sockPath, "");

                var result = DaemonManager.ReapStaleDaemon();
                Assert.Equal(DaemonManager.ReapStatus.Live, result.Status);
                Assert.Contains("non-daemon cmdline", result.Detail);
                Assert.False(File.Exists(pidPath));
                Assert.True(File.Exists(sockPath));
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void ReapStaleDaemon_CurrentPidAncientMtime_IsLive_PidReused_SocketNeverUnlinked()
    {
        lock (TestEnv.EnvGate)
        {
            var dir = TestEnv.NewTempDir("dm-daemon-reused");
            try
            {
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                var pidPath = Path.Combine(dir, "evald.pid");
                var sockPath = Path.Combine(dir, "evald.sock");
                env.Set("SSG_DAEMON_PID", pidPath);
                env.Set("SSG_DAEMON_SOCKET", sockPath);

                File.WriteAllText(pidPath, SelfPidStr);
                File.SetLastWriteTimeUtc(pidPath, new DateTime(2000, 1, 1, 0, 0, 0, DateTimeKind.Utc));
                File.WriteAllText(sockPath, "");

                var result = DaemonManager.ReapStaleDaemon();
                Assert.Equal(DaemonManager.ReapStatus.Live, result.Status);
                Assert.Contains("pidfile-reused signal for PID=", result.Detail);
                Assert.Contains("leaving socket intact", result.Detail);
                Assert.False(File.Exists(pidPath));
                Assert.True(File.Exists(sockPath));
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void ReapStaleDaemon_NoPidValueInFile_IsCleanedOrphan()
    {
        lock (TestEnv.EnvGate)
        {
            var dir = TestEnv.NewTempDir("dm-daemon-orphan");
            try
            {
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                var pidPath = Path.Combine(dir, "evald.pid");
                var sockPath = Path.Combine(dir, "evald.sock");
                env.Set("SSG_DAEMON_PID", pidPath);
                env.Set("SSG_DAEMON_SOCKET", sockPath);

                File.WriteAllText(pidPath, "not-a-pid");
                File.WriteAllText(sockPath, "");

                var result = DaemonManager.ReapStaleDaemon();
                Assert.Equal(DaemonManager.ReapStatus.CleanedOrphan, result.Status);
                Assert.Contains("orphan socket at", result.Detail);
                Assert.False(File.Exists(sockPath));
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void PidFromDetail_MatchesEmbeddedPid()
    {
        Assert.Equal(4242, DaemonManager.PidFromDetail("reaped PID-reused daemon PID=4242 (foo)"));
    }

    [Fact]
    public void PidFromDetail_NoMatch_IsNull()
    {
        Assert.Null(DaemonManager.PidFromDetail("no serve PID file"));
        Assert.Null(DaemonManager.PidFromDetail(""));
        Assert.Null(DaemonManager.PidFromDetail("PID=notanumber"));
    }

    [Fact]
    public void PidFromDetail_TakesFirstPidWhenMultiple()
    {
        Assert.Equal(7, DaemonManager.PidFromDetail("PID=7 paired with PID=8"));
    }

    [Fact]
    public void ReapStatusText_MapsEachStatusToKebab()
    {
        Assert.Equal("cleaned-orphan", DaemonManager.ReapStatusText(DaemonManager.ReapStatus.CleanedOrphan));
        Assert.Equal("cleaned-dead", DaemonManager.ReapStatusText(DaemonManager.ReapStatus.CleanedDead));
        Assert.Equal("live", DaemonManager.ReapStatusText(DaemonManager.ReapStatus.Live));
        Assert.Equal("blocked", DaemonManager.ReapStatusText(DaemonManager.ReapStatus.Blocked));
        Assert.Equal("absent", DaemonManager.ReapStatusText(DaemonManager.ReapStatus.Absent));
    }

    [Fact]
    public void ReapStatusText_UnknownStatus_FallsBackToAbsent()
    {
        Assert.Equal("absent", DaemonManager.ReapStatusText((DaemonManager.ReapStatus)999));
    }

    [Fact]
    public void BuildDaemonRecoveryText_ContainsElevatedPowerShell_AndDetail()
    {
        const string detail = "daemon PID=1234 is alive but not signalable";
        var text = DaemonManager.BuildDaemonRecoveryText(detail);
        Assert.Contains("elevated PowerShell", text);
        Assert.Contains(detail, text);
        Assert.Contains("Get-Process ssg", text);
        Assert.Contains(@".sigmashake\run", text);
    }

    [Fact]
    public void BuildServeRecoveryText_ContainsElevatedPowerShell_AndDetail()
    {
        const string detail = "serve PID=5678 is alive but not signalable";
        var text = DaemonManager.BuildServeRecoveryText(detail);
        Assert.Contains("elevated PowerShell", text);
        Assert.Contains(detail, text);
        Assert.Contains("Get-Process ssg", text);
        Assert.Contains("servd.pid", text);
    }

    [Fact]
    public void ServePidPath_IsUnderSigmashakeHome()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("dm-servepidpath");
            var expected = Path.Combine(home.HomeDir, "servd.pid");
            Assert.Equal(expected, DaemonManager.ServePidPath());
        }
    }

    [Fact]
    public void ReadServePidIfAlive_NoFile_IsNull()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("dm-readserve-none");
            Assert.Null(DaemonManager.ReadServePidIfAlive());
        }
    }

    [Fact]
    public void ReadServePidIfAlive_CurrentPid_ReturnsThatPid()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("dm-readserve-self");
            File.WriteAllText(home.Path("servd.pid"), SelfPidStr);
            Assert.Equal(SelfPid, DaemonManager.ReadServePidIfAlive());
        }
    }

    [Fact]
    public void ReadServePidIfAlive_DeadPid_IsNull()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("dm-readserve-dead");
            File.WriteAllText(
                home.Path("servd.pid"),
                DeadChildPid().ToString(CultureInfo.InvariantCulture));
            Assert.Null(DaemonManager.ReadServePidIfAlive());
        }
    }

    [Fact]
    public void UnlinkIfExists_DeletesExistingFile()
    {
        var dir = TestEnv.NewTempDir("dm-unlink-exists");
        try
        {
            var path = Path.Combine(dir, "victim.txt");
            File.WriteAllText(path, "x");
            Assert.True(File.Exists(path));

            DaemonManager.UnlinkIfExists(path);
            Assert.False(File.Exists(path));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void UnlinkIfExists_MissingFile_IsNoOp_DoesNotThrow()
    {
        var dir = TestEnv.NewTempDir("dm-unlink-missing");
        try
        {
            var path = Path.Combine(dir, "ghost.txt");
            var ex = Record.Exception(() => DaemonManager.UnlinkIfExists(path));
            Assert.Null(ex);
            Assert.False(File.Exists(path));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void UnlinkIfExists_UndeletablePath_SwallowsError()
    {
        var dir = TestEnv.NewTempDir("dm-unlink-dir");
        try
        {
            var ex = Record.Exception(() => DaemonManager.UnlinkIfExists(dir));
            Assert.Null(ex);
            Assert.True(Directory.Exists(dir));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void BundledSsgVersion_MissingBinary_IsNull()
    {
        var bogus = Path.Combine(TestEnv.NewTempDir("dm-bundled"), "no-such-ssg.exe");
        Assert.Null(DaemonManager.BundledSsgVersion(bogus));
    }

    private static int FreeLoopbackPort()
    {
        var l = new System.Net.Sockets.TcpListener(IPAddress.Loopback, 0);
        l.Start();
        int port = ((IPEndPoint)l.LocalEndpoint).Port;
        l.Stop();
        return port;
    }

    private static (HttpListener listener, int port) StartHealthListener(string json, int status = 200)
    {
        for (int attempt = 0; attempt < 5; attempt++)
        {
            int port = FreeLoopbackPort();
            var listener = new HttpListener();
            listener.Prefixes.Add($"http://127.0.0.1:{port}/");
            try
            {
                listener.Start();
            }
            catch
            {
                try { listener.Close(); } catch { }
                continue;
            }

            _ = Task.Run(async () =>
            {
                try
                {
                    var ctx = await listener.GetContextAsync().ConfigureAwait(false);
                    var bytes = Encoding.UTF8.GetBytes(json);
                    ctx.Response.StatusCode = status;
                    ctx.Response.ContentType = "application/json";
                    ctx.Response.ContentLength64 = bytes.Length;
                    await ctx.Response.OutputStream.WriteAsync(bytes).ConfigureAwait(false);
                    ctx.Response.OutputStream.Close();
                    ctx.Response.Close();
                }
                catch
                {
                }
            });
            return (listener, port);
        }
        throw new InvalidOperationException("could not bind an HttpListener on a free loopback port");
    }

    [Fact]
    public async Task ProbeServeAsync_ValidHealthJson_ReturnsVersionAndPid()
    {
        var (listener, port) = StartHealthListener("{\"version\":\"9.9.9\",\"pid\":1234}");
        try
        {
            var info = await DaemonManager.ProbeServeAsync(port);
            Assert.NotNull(info);
            Assert.Equal("9.9.9", info!.Value.Version);
            Assert.Equal(1234, info.Value.Pid);
        }
        finally { listener.Stop(); }
    }

    [Fact]
    public async Task ProbeServeAsync_MissingFields_ReturnsNullFields_NotNullStruct()
    {
        var (listener, port) = StartHealthListener("{}");
        try
        {
            var info = await DaemonManager.ProbeServeAsync(port);
            Assert.NotNull(info);
            Assert.Null(info!.Value.Version);
            Assert.Null(info.Value.Pid);
        }
        finally { listener.Stop(); }
    }

    [Fact]
    public async Task ProbeServeAsync_Non2xx_ReturnsNull()
    {
        var (listener, port) = StartHealthListener("{\"version\":\"9.9.9\"}", status: 500);
        try
        {
            Assert.Null(await DaemonManager.ProbeServeAsync(port));
        }
        finally { listener.Stop(); }
    }

    [Fact]
    public async Task ProbeServeAsync_NonJsonBody_ReturnsNull_ViaParseCatch()
    {
        var (listener, port) = StartHealthListener("not json at all");
        try
        {
            Assert.Null(await DaemonManager.ProbeServeAsync(port));
        }
        finally { listener.Stop(); }
    }

    [Fact]
    public async Task ProbeServeAsync_NonObjectJson_YieldsNullFields()
    {
        var (listener, port) = StartHealthListener("[1,2,3]");
        try
        {
            var info = await DaemonManager.ProbeServeAsync(port);
            Assert.NotNull(info);
            Assert.Null(info!.Value.Version);
            Assert.Null(info.Value.Pid);
        }
        finally { listener.Stop(); }
    }

    [Fact]
    public async Task ProbeServeAsync_UnboundPort_ReturnsNull()
    {
        int port = FreeLoopbackPort();
        Assert.Null(await DaemonManager.ProbeServeAsync(port));
    }

    [Fact]
    public async Task ProbeServeAsync_WithDashboardTokenPresent_StillProbes()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("dm-probe-token");
            File.WriteAllText(home.Path("dashboard.token"), "{\"token\":\"abc123\"}");

            var (listener, port) = StartHealthListener("{\"version\":\"1.2.3\",\"pid\":42}");
            try
            {
                var info = await DaemonManager.ProbeServeAsync(port);
                Assert.NotNull(info);
                Assert.Equal("1.2.3", info!.Value.Version);
                Assert.Equal(42, info.Value.Pid);
            }
            finally { listener.Stop(); }
        }
    }

    [Fact]
    public async Task ScanPortsAsync_NothingListening_NoAdopt_NoStale()
    {
        var ports = new[] { FreeLoopbackPort(), FreeLoopbackPort() };

        foreach (var version in new string?[] { null, "0.0.0-nonexistent" })
        {
            var scan = await DaemonManager.ScanPortsAsync(version, ports);
            Assert.Null(scan.AdoptPort);
            Assert.Empty(scan.StaleServePids);
        }
    }
}
