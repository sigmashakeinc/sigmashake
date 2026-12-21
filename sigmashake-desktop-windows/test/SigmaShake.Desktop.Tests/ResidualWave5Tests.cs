using System;
using System.Collections.Concurrent;
using System.Collections.Generic;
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

public sealed class ResidualWave5Tests
{
    private const string LatestUrl =
        "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest.json";

    private const string InstallerUrl =
        "https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v9.9.9/SigmaShakeDesktop-Setup.exe";

    private const string TokenFileName = "dashboard.token";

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
    public async Task CheckForUpdateAsync_SecondConcurrentCheck_SkipsViaInFlightGuard()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("rw5-inflight");
            using var handler = new GatedHandler();
            var sha = Sha256Hex(Encoding.UTF8.GetBytes("inflight-payload"));
            UpdateState.MarkNotified(sha, "99.0.0");
            handler.LatestBody = LatestJson("99.0.0", InstallerUrl, sha);

            var updater = new Updater(() => null, () => { }, handler, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                var first = Task.Run(() => updater.CheckForUpdateAsync());

                Assert.True(
                    WaitUntil(() => handler.LatestEntered >= 1, TimeSpan.FromSeconds(2)),
                    "first latest.json GET never entered the handler");

                await updater.CheckForUpdateAsync();

                Assert.Equal(1, handler.LatestEntered);

                handler.Release();
                await first.WaitAsync(TimeSpan.FromSeconds(5));

                Assert.True(updater.UpdateReadyToApply);
                Assert.Equal("99.0.0", updater.PendingVersion);
                Assert.Equal(1, handler.LatestEntered);
            }
            finally
            {
                handler.Release();
                updater.Stop();
            }
        }
    }

    [Fact]
    public void CheckForUpdateAsync_Http500_IsSwallowed_NoPendingUpdate()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rw5-http500");
            using var handler = new StatusHandler(HttpStatusCode.InternalServerError);
            var updater = new Updater(() => null, () => { }, handler, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                var ex = Record.Exception(
                    () => updater.CheckForUpdateAsync().GetAwaiter().GetResult());
                Assert.Null(ex);
                Assert.False(updater.UpdateReadyToApply);
                Assert.Null(updater.PendingVersion);
            }
            finally
            {
                updater.Stop();
            }
        }
    }

    [Fact]
    public async Task CheckForUpdateAsync_Http503_IsSwallowed_NoPendingUpdate()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("rw5-http503");
            using var handler = new StatusHandler(HttpStatusCode.ServiceUnavailable);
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
    }

    [Fact]
    public async Task CheckForUpdateAsync_NewerVersionOnSecondPoll_RefreshesTrayAgain()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("rw5-versionbump");

            var sha1 = Sha256Hex(Encoding.UTF8.GetBytes("payload-v99"));
            var sha2 = Sha256Hex(Encoding.UTF8.GetBytes("payload-v100"));
            UpdateState.MarkNotified(sha1, "99.0.0");

            using var handler = new SwappableHandler
            {
                LatestBody = LatestJson("99.0.0", InstallerUrl, sha1),
            };

            var refreshes = 0;
            var updater = new Updater(
                () => null, () => Interlocked.Increment(ref refreshes), handler, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                await updater.CheckForUpdateAsync();
                Assert.True(updater.UpdateReadyToApply);
                Assert.Equal("99.0.0", updater.PendingVersion);
                Assert.Equal(1, refreshes);

                UpdateState.MarkNotified(sha2, "100.0.0");
                handler.LatestBody = LatestJson("100.0.0", InstallerUrl, sha2);
                await updater.CheckForUpdateAsync();

                Assert.True(updater.UpdateReadyToApply);
                Assert.Equal("100.0.0", updater.PendingVersion);
                Assert.Equal(2, refreshes);
            }
            finally
            {
                updater.Stop();
            }
        }
    }

    [Fact]
    public async Task CheckForUpdateAsync_NotifyPost_CarriesTokenHeader_WhenTokenFilePresent()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("rw5-notify-token");
            const string token = "tok-rw5-abc-123";
            File.WriteAllText(home.Path(TokenFileName), $"{{\"token\":\"{token}\"}}");

            var sha = Sha256Hex(Encoding.UTF8.GetBytes("notify-token-payload"));
            UpdateState.MarkNotified(sha, "99.0.0");

            using var handler = new RecordingNotifyHandler
            {
                LatestBody = LatestJson("99.0.0", InstallerUrl, sha),
            };

            var updater = new Updater(() => 5599, () => { }, handler, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                await updater.CheckForUpdateAsync();
                Assert.True(updater.UpdateReadyToApply);

                Assert.True(
                    WaitUntil(() => !handler.Notifies.IsEmpty, TimeSpan.FromSeconds(2)),
                    "notify POST never landed");
                Assert.True(handler.Notifies.TryDequeue(out var rec));
                Assert.Contains("/api/notify-desktop-update", rec.Url);
                Assert.Equal(token, rec.Token);
                Assert.Contains(sha, rec.Body);
            }
            finally
            {
                updater.Stop();
            }
        }
    }

    [Fact]
    public async Task CheckForUpdateAsync_NotifyPost_NoTokenHeader_WhenTokenFileAbsent()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("rw5-notify-notoken");
            var sha = Sha256Hex(Encoding.UTF8.GetBytes("notify-notoken-payload"));
            UpdateState.MarkNotified(sha, "99.0.0");

            using var handler = new RecordingNotifyHandler
            {
                LatestBody = LatestJson("99.0.0", InstallerUrl, sha),
            };

            var updater = new Updater(() => 5599, () => { }, handler, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                await updater.CheckForUpdateAsync();

                Assert.True(
                    WaitUntil(() => !handler.Notifies.IsEmpty, TimeSpan.FromSeconds(2)),
                    "notify POST never landed");
                Assert.True(handler.Notifies.TryDequeue(out var rec));
                Assert.Null(rec.Token);
                Assert.Contains(sha, rec.Body);
            }
            finally
            {
                updater.Stop();
            }
        }
    }

    [Fact]
    public void CheckForUpdateAsync_NotifyPostThrows_IsSwallowed_StillReady()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rw5-notify-throws");
            var sha = Sha256Hex(Encoding.UTF8.GetBytes("notify-throw-payload"));
            UpdateState.MarkNotified(sha, "99.0.0");

            using var handler = new ThrowingNotifyHandler
            {
                LatestBody = LatestJson("99.0.0", InstallerUrl, sha),
            };

            var updater = new Updater(() => 5599, () => { }, handler, manifestGate: UpdaterTestGates.AllowAll);
            try
            {
                var ex = Record.Exception(
                    () => updater.CheckForUpdateAsync().GetAwaiter().GetResult());
                Assert.Null(ex);
                Assert.True(updater.UpdateReadyToApply);

                Assert.True(
                    WaitUntil(() => handler.NotifyAttempts >= 1, TimeSpan.FromSeconds(2)),
                    "notify POST was never attempted");
                WaitUntil(() => false, TimeSpan.FromMilliseconds(120));
                Assert.True(updater.UpdateReadyToApply);
            }
            finally
            {
                updater.Stop();
            }
        }
    }

    private sealed class GatedHandler : HttpMessageHandler
    {
        public string LatestBody { get; set; } = "";
        private int _latestEntered;
        public int LatestEntered => Volatile.Read(ref _latestEntered);

        private readonly ManualResetEventSlim _gate = new(initialState: false);
        public void Release() => _gate.Set();

        protected override async Task<HttpResponseMessage> SendAsync(
            HttpRequestMessage request, CancellationToken cancellationToken)
        {
            if (string.Equals(request.RequestUri!.AbsoluteUri, LatestUrl, StringComparison.Ordinal))
            {
                Interlocked.Increment(ref _latestEntered);
                _gate.Wait(cancellationToken);
                var resp = new HttpResponseMessage(HttpStatusCode.OK)
                {
                    Content = new StringContent(LatestBody, Encoding.UTF8, "application/json"),
                };
                return await Task.FromResult(resp).ConfigureAwait(false);
            }
            return new HttpResponseMessage(HttpStatusCode.NotFound);
        }

        protected override void Dispose(bool disposing)
        {
            if (disposing) _gate.Dispose();
            base.Dispose(disposing);
        }
    }

    private sealed class StatusHandler : HttpMessageHandler
    {
        private readonly HttpStatusCode _status;
        public StatusHandler(HttpStatusCode status) => _status = status;

        protected override Task<HttpResponseMessage> SendAsync(
            HttpRequestMessage request, CancellationToken cancellationToken)
        {
            if (string.Equals(request.RequestUri!.AbsoluteUri, LatestUrl, StringComparison.Ordinal))
                return Task.FromResult(new HttpResponseMessage(_status));
            return Task.FromResult(new HttpResponseMessage(HttpStatusCode.NotFound));
        }
    }

    private sealed class SwappableHandler : HttpMessageHandler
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

    private readonly record struct NotifyRecord(string Url, string Body, string? Token);

    private sealed class RecordingNotifyHandler : HttpMessageHandler
    {
        public string LatestBody { get; set; } = "";
        public ConcurrentQueue<NotifyRecord> Notifies { get; } = new();

        protected override async Task<HttpResponseMessage> SendAsync(
            HttpRequestMessage request, CancellationToken cancellationToken)
        {
            var path = request.RequestUri!.AbsolutePath;
            if (path.EndsWith("/api/notify-desktop-update", StringComparison.Ordinal))
            {
                string body = request.Content is null
                    ? ""
                    : await request.Content.ReadAsStringAsync(cancellationToken).ConfigureAwait(false);
                string? token = request.Headers.TryGetValues("X-SigmaShake-Token", out var vals)
                    ? FirstOrNull(vals)
                    : null;
                Notifies.Enqueue(new NotifyRecord(request.RequestUri!.AbsoluteUri, body, token));
                return new HttpResponseMessage(HttpStatusCode.OK);
            }

            if (string.Equals(request.RequestUri!.AbsoluteUri, LatestUrl, StringComparison.Ordinal))
            {
                return new HttpResponseMessage(HttpStatusCode.OK)
                {
                    Content = new StringContent(LatestBody, Encoding.UTF8, "application/json"),
                };
            }
            return new HttpResponseMessage(HttpStatusCode.NotFound);
        }

        private static string? FirstOrNull(IEnumerable<string> values)
        {
            foreach (var v in values) return v;
            return null;
        }
    }

    private sealed class ThrowingNotifyHandler : HttpMessageHandler
    {
        public string LatestBody { get; set; } = "";
        private int _notifyAttempts;
        public int NotifyAttempts => Volatile.Read(ref _notifyAttempts);

        protected override Task<HttpResponseMessage> SendAsync(
            HttpRequestMessage request, CancellationToken cancellationToken)
        {
            var path = request.RequestUri!.AbsolutePath;
            if (path.EndsWith("/api/notify-desktop-update", StringComparison.Ordinal))
            {
                Interlocked.Increment(ref _notifyAttempts);
                throw new HttpRequestException("notify POST refused (test)");
            }

            if (string.Equals(request.RequestUri!.AbsoluteUri, LatestUrl, StringComparison.Ordinal))
            {
                return Task.FromResult(new HttpResponseMessage(HttpStatusCode.OK)
                {
                    Content = new StringContent(LatestBody, Encoding.UTF8, "application/json"),
                });
            }
            return Task.FromResult(new HttpResponseMessage(HttpStatusCode.NotFound));
        }
    }
}
