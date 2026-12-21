using System;
using System.IO;
using System.Net;
using System.Net.Http;
using System.Threading;
using System.Threading.Tasks;

using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Rpc;
using SigmaShake.Desktop.Update;

using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class Harvest90Tests
{
    private const string LatestUrl =
        "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest.json";

    private const string WindowStateFile = "desktop-window-state.json";

    private static bool WaitUntil(Func<bool> predicate, TimeSpan budget)
    {
        var deadline = DateTime.UtcNow + budget;
        while (DateTime.UtcNow < deadline)
        {
            if (predicate()) return true;
            Thread.Sleep(25);
        }
        return predicate();
    }

    [Fact]
    public void SaveWindowFrame_ReplaceFails_SaveStoreRethrows_FlushSwallows_SeedIntact()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("h90-ws-savestore-throws");
            var path = home.Path(WindowStateFile);

            var seedJson =
                "{\"version\":1,\"windows\":{\"seed\":{\"x\":1,\"y\":2,\"width\":900,\"height\":700}}}";
            File.WriteAllText(path, seedJson);

            const string targetId = "h90-target";
            var targetFrame = new WindowFrame(10, 20, 1024, 768);

            using (new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.Read))
            {
                WindowState.SaveWindowFrame(targetId, targetFrame);

                var flushed = WaitUntil(
                    () => !PendingContains(targetId), TimeSpan.FromSeconds(5));
                Assert.True(flushed, "the debounce flush never completed within the budget");

                Assert.Empty(Directory.GetFiles(home.HomeDir, WindowStateFile + ".*.tmp"));
            }

            Assert.Null(WindowState.LoadWindowFrame(targetId));
            var seed = WindowState.LoadWindowFrame("seed");
            Assert.NotNull(seed);
            Assert.Equal(new WindowFrame(1, 2, 900, 700), seed);
        }
    }

    private static bool PendingContains(string id)
    {
        var field = typeof(WindowState).GetField(
            "Pending",
            System.Reflection.BindingFlags.NonPublic | System.Reflection.BindingFlags.Static);
        Assert.NotNull(field);
        var dict = field!.GetValue(null);
        Assert.NotNull(dict);
        var contains = dict!.GetType().GetMethod("ContainsKey", new[] { typeof(string) })!;
        return (bool)contains.Invoke(dict, new object[] { id })!;
    }

    [Fact]
    public void RemoveWindowsDesktopShortcut_WhenLnkUndeletable_HitsCatch_StillAttempted()
    {
        using var env = new EnvScope("USERPROFILE");
        var fakeProfile = TestEnv.NewTempDir("h90-ssgcli-profile");
        try
        {
            lock (TestEnv.EnvGate)
            {
                env.Set("USERPROFILE", fakeProfile);

                var desktop = Path.Combine(fakeProfile, "Desktop");
                Directory.CreateDirectory(desktop);
                var lnk = Path.Combine(desktop, "SigmaShake Desktop.lnk");
                File.WriteAllText(lnk, "stub");

                using (new FileStream(lnk, FileMode.Open, FileAccess.Read, FileShare.None))
                {
                    var (attempted, detail) = SsgCli.RemoveWindowsDesktopShortcut();

                    Assert.True(attempted);
                    Assert.Contains("failed to remove", detail);
                    Assert.Contains("SigmaShake Desktop.lnk", detail);
                    Assert.True(File.Exists(lnk));
                }
            }
        }
        finally
        {
            TestEnv.TryDeleteDir(fakeProfile);
        }
    }

    [Fact]
    public void DaemonPidPath_FallsBackToProfileFolder_WhenHomeAndUserProfileBothUnset()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope(
                "HOME", "USERPROFILE",
                "SSG_DAEMON_PID", "SSG_WORKSPACE_NS", "SSG_PROJECT_CWD");
            env.Set("HOME", null);
            env.Set("USERPROFILE", null);
            env.Set("SSG_DAEMON_PID", null);
            env.Set("SSG_PROJECT_CWD", null);
            const string ns = "00ffee00ffee0001";
            env.Set("SSG_WORKSPACE_NS", ns);

            var profile = Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
            Assert.False(string.IsNullOrEmpty(profile));

            var expected = Path.Combine(profile, ".sigmashake", "run", ns, "evald.pid");
            Assert.Equal(expected, ProcQuery.DaemonPidPath());
        }
    }

    [Fact]
    public void DaemonSocketPath_FallsBackToProfileFolder_WhenHomeAndUserProfileBothUnset()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope(
                "HOME", "USERPROFILE",
                "SSG_DAEMON_SOCKET", "SSG_WORKSPACE_NS", "SSG_PROJECT_CWD");
            env.Set("HOME", null);
            env.Set("USERPROFILE", null);
            env.Set("SSG_DAEMON_SOCKET", null);
            env.Set("SSG_PROJECT_CWD", null);
            const string ns = "00ffee00ffee0002";
            env.Set("SSG_WORKSPACE_NS", ns);

            var profile = Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
            var expected = Path.Combine(profile, ".sigmashake", "run", ns, "evald.sock");
            Assert.Equal(expected, ProcQuery.DaemonSocketPath());
        }
    }

    [Fact]
    public void Start_InitialTimerFires_FireCheckRunsCheck_Inert404_NoThrow()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("h90-updater-firecheck");
            using var handler = new Count404Handler();
            var updater = new Updater(() => null, () => { }, handler, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                updater.Start();

                var fired = WaitUntil(
                    () => handler.LatestGets >= 1, TimeSpan.FromSeconds(12));

                Assert.True(fired, "the initial timer never drove a latest.json GET via FireCheck");
                Assert.False(updater.UpdateReadyToApply);
                Assert.Null(updater.PendingVersion);
            }
            finally
            {
                updater.Stop();
            }
        }
    }

    private sealed class Count404Handler : HttpMessageHandler
    {
        private int _latestGets;
        public int LatestGets => Volatile.Read(ref _latestGets);

        protected override Task<HttpResponseMessage> SendAsync(
            HttpRequestMessage request, CancellationToken cancellationToken)
        {
            if (string.Equals(request.RequestUri!.AbsoluteUri, LatestUrl, StringComparison.Ordinal))
                Interlocked.Increment(ref _latestGets);
            return Task.FromResult(new HttpResponseMessage(HttpStatusCode.NotFound));
        }
    }
}
