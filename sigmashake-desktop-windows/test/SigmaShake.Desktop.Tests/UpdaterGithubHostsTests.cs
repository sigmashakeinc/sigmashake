using System;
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

public sealed class UpdaterGithubHostsTests
{
    private const string LatestUrl =
        "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest.json";

    private const string InstallerUrl =
        "https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v99.0.0/SigmaShakeDesktop-Setup-99.0.0.exe";

    private const string AssetUrl =
        "https://release-assets.githubusercontent.com/github-production-release-asset/1/SigmaShakeDesktop-Setup-99.0.0.exe";

    private sealed class ScriptHandler : HttpMessageHandler
    {
        private readonly object _gate = new();

        public Dictionary<string, Func<HttpResponseMessage>> Routes { get; } = new(StringComparer.Ordinal);

        public List<string> Requested { get; } = new();

        protected override Task<HttpResponseMessage> SendAsync(
            HttpRequestMessage request, CancellationToken cancellationToken)
        {
            var uri = request.RequestUri!.AbsoluteUri;
            lock (_gate)
            {
                Requested.Add(uri);
            }

            return Task.FromResult(
                Routes.TryGetValue(uri, out var make) ? make() : new HttpResponseMessage(HttpStatusCode.NotFound));
        }
    }

    private static HttpResponseMessage Redirect(string target)
    {
        var response = new HttpResponseMessage(HttpStatusCode.Found);
        response.Headers.Location = new Uri(target, UriKind.RelativeOrAbsolute);
        return response;
    }

    private static HttpResponseMessage Ok(byte[] bytes) =>
        new(HttpStatusCode.OK) { Content = new ByteArrayContent(bytes) };

    private static string Sha256Hex(byte[] data) =>
        Convert.ToHexString(SHA256.HashData(data)).ToLowerInvariant();

    private static string ManifestJson(string version, string sha, string? noticeJson = null)
    {
        var notice = noticeJson is null ? "" : $",\"notice\":{noticeJson}";
        return $"{{\"version\":\"{version}\",\"url\":\"{InstallerUrl}\",\"sha256\":\"{sha}\"{notice}}}";
    }

    private static HttpResponseMessage Json(string body) =>
        new(HttpStatusCode.OK) { Content = new StringContent(body, Encoding.UTF8, "application/json") };

    private static async Task<string?> ApplyThrough(ScriptHandler handler, byte[] bytes, string tag)
    {
        var sha = Sha256Hex(bytes);
        handler.Routes[LatestUrl] = () => Json(ManifestJson("99.0.0", sha));
        UpdateState.MarkNotified(sha, "99.0.0");

        string? launched = null;
        var updater = new Updater(
            () => null, () => { }, handler, p => launched = p, _ => true, manifestGate: UpdaterTestGates.AllowAll);
        try
        {
            await updater.CheckForUpdateAsync();
            Assert.True(updater.UpdateReadyToApply, tag);
            await updater.ApplyPendingUpdateAsync();
            return launched;
        }
        finally
        {
            updater.Stop();
        }
    }

    private static void CleanupInstaller(string? path)
    {
        try
        {
            if (path is not null && File.Exists(path)) File.Delete(path);
        }
        catch (IOException)
        {
        }
    }

    [Fact]
    public async Task Installer_RedirectToGithubusercontent_IsFollowed_AndLaunched()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-gh-redirect-ok");
            var bytes = Encoding.UTF8.GetBytes("genuine-installer-bytes");
            var handler = new ScriptHandler();
            handler.Routes[InstallerUrl] = () => Redirect(AssetUrl);
            handler.Routes[AssetUrl] = () => Ok(bytes);

            var launched = await ApplyThrough(handler, bytes, "redirect-ok");

            Assert.NotNull(launched);
            Assert.Contains(AssetUrl, handler.Requested);
            CleanupInstaller(launched);
        }
    }

    [Theory]
    [InlineData("https://evilgithubusercontent.com/x/Setup.exe")]
    [InlineData("https://githubusercontent.com.evil.example/x/Setup.exe")]
    [InlineData("http://release-assets.githubusercontent.com/x/Setup.exe")]
    [InlineData("https://user:pw" + "@release-assets.githubusercontent.com/x/Setup.exe")]
    [InlineData("https://release-assets.githubusercontent.com:8443/x/Setup.exe")]
    [InlineData("https://evil.example/x/Setup.exe")]
    [InlineData("https://download.sigmashake.com/desktop/windows/Setup.exe")]
    public async Task Installer_RedirectToAnyOtherHost_IsRefused_AndNeverLaunched(string target)
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-gh-redirect-bad");
            var bytes = Encoding.UTF8.GetBytes("genuine-installer-bytes");
            var handler = new ScriptHandler();
            handler.Routes[InstallerUrl] = () => Redirect(target);
            handler.Routes[target] = () => Ok(bytes);

            var launched = await ApplyThrough(handler, bytes, "redirect-bad");

            Assert.Null(launched);
            Assert.DoesNotContain(target, handler.Requested);
        }
    }

    [Fact]
    public async Task Installer_MoreThanFiveRedirects_IsRefused()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-gh-redirect-loop");
            var bytes = Encoding.UTF8.GetBytes("genuine-installer-bytes");
            var handler = new ScriptHandler();
            handler.Routes[InstallerUrl] = () => Redirect(AssetUrl);
            handler.Routes[AssetUrl] = () => Redirect(AssetUrl);

            var launched = await ApplyThrough(handler, bytes, "redirect-loop");

            Assert.Null(launched);
            Assert.True(handler.Requested.Count <= 8, "the hop limit must stop the loop");
        }
    }

    private const string ManifestAssetUrl =
        "https://release-assets.githubusercontent.com/github-production-release-asset/2/desktop-windows-latest.json";

    private const string SignatureAssetUrl =
        "https://release-assets.githubusercontent.com/github-production-release-asset/3/desktop-windows-latest-99.1.0.sig.json";

    private static async Task<(bool Ready, string? Version)> CheckWithRealGate(ScriptHandler handler)
    {
        var updater = new Updater(
            () => null, () => { }, handler,
            manifestGate: UpdateManifestSignature.CreateGate(UpdateManifestSignatureFixtures.PublicKeySpkiHex));
        try
        {
            await updater.CheckForUpdateAsync();
            return (updater.UpdateReadyToApply, updater.PendingVersion);
        }
        finally
        {
            updater.Stop();
        }
    }

    [Fact]
    public async Task Manifest_AndSignature_RedirectToGithubusercontent_AreFollowed_AndTheUpdateIsOffered()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-gh-manifest-redirect-ok");
            var handler = new ScriptHandler();
            handler.Routes[LatestUrl] = () => Redirect(ManifestAssetUrl);
            handler.Routes[ManifestAssetUrl] = () => Ok(UpdateManifestSignatureFixtures.ManifestBytes());
            handler.Routes[UpdateManifestSignature.SignatureUrl(UpdateManifestSignatureFixtures.Version)] =
                () => Redirect(SignatureAssetUrl);
            handler.Routes[SignatureAssetUrl] = () => Ok(UpdateManifestSignatureFixtures.SignatureDocument());

            var (ready, version) = await CheckWithRealGate(handler);

            Assert.True(ready);
            Assert.Equal(UpdateManifestSignatureFixtures.Version, version);
            Assert.Contains(ManifestAssetUrl, handler.Requested);
            Assert.Contains(SignatureAssetUrl, handler.Requested);
        }
    }

    [Fact]
    public async Task Signature_RedirectToANotAllowedHost_IsNeverRequested_AndTheUpdateIsRefused()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-gh-sig-redirect-bad");
            const string badTarget = "https://evil.example/desktop-windows-latest-99.1.0.sig.json";
            var handler = new ScriptHandler();
            handler.Routes[LatestUrl] = () => Ok(UpdateManifestSignatureFixtures.ManifestBytes());
            handler.Routes[UpdateManifestSignature.SignatureUrl(UpdateManifestSignatureFixtures.Version)] =
                () => Redirect(badTarget);
            handler.Routes[badTarget] = () => Ok(UpdateManifestSignatureFixtures.SignatureDocument());

            var (ready, _) = await CheckWithRealGate(handler);

            Assert.False(ready);
            Assert.DoesNotContain(badTarget, handler.Requested);
        }
    }

    [Theory]
    [InlineData("https://evilgithubusercontent.com/latest.json")]
    [InlineData("https://githubusercontent.com.evil.example/latest.json")]
    [InlineData("http://release-assets.githubusercontent.com/latest.json")]
    [InlineData("https://download.sigmashake.com/desktop/windows/latest.json")]
    public async Task Manifest_RedirectToANotAllowedHost_IsNeverRequested(string target)
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-gh-manifest-redirect-bad");
            var handler = new ScriptHandler();
            handler.Routes[LatestUrl] = () => Redirect(target);
            handler.Routes[target] = () => Ok(UpdateManifestSignatureFixtures.ManifestBytes());

            var (ready, _) = await CheckWithRealGate(handler);

            Assert.False(ready);
            Assert.DoesNotContain(target, handler.Requested);
        }
    }

    [Theory]
    [InlineData("https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v1.0.0/a.exe", true)]
    [InlineData("https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest.json", true)]
    [InlineData("https://example.github.io/x", false)]
    [InlineData("https://objects.githubusercontent.com/x", true)]
    [InlineData("https://release-assets.githubusercontent.com/x", true)]
    [InlineData("https://githubusercontent.com/x", false)]
    [InlineData("https://evilgithubusercontent.com/x", false)]
    [InlineData("https://github.com.evil.example/x", false)]
    [InlineData("http://github.com/x", false)]
    [InlineData("https://github.com:444/x", false)]
    [InlineData("https://u:p" + "@github.com/x", false)]
    [InlineData("https://download.sigmashake.com/x", false)]
    public void RedirectTarget_AcceptsOnlyGithubAndGithubusercontent_OverPlainHttps(string url, bool allowed)
    {
        Assert.Equal(allowed, UpdateUrlPolicy.IsAllowedRedirectTarget(new Uri(url)));
    }

    [Fact]
    public void RedirectTarget_NullAndRelative_AreRefused()
    {
        Assert.False(UpdateUrlPolicy.IsAllowedRedirectTarget(null));
        Assert.False(UpdateUrlPolicy.IsAllowedRedirectTarget(new Uri("/relative/path", UriKind.Relative)));
    }

    private const string NoticeJson =
        "{\"id\":\"oss-2026-12\",\"text\":\"SigmaShake is now open source (Apache-2.0) and free.\",\"url\":\"https://github.com/sigmashakeinc/sigmashake\"}";

    private static async Task<List<(string Title, string Body)>> CheckTwice(string manifest, string tag)
    {
        var toasts = new List<(string Title, string Body)>();
        var handler = new ScriptHandler();
        handler.Routes[LatestUrl] = () => Json(manifest);
        var updater = new Updater(
            () => null, () => { }, handler, manifestGate: UpdaterTestGates.AllowAll,
            showNoticeToast: (title, body) => toasts.Add((title, body)));
        try
        {
            await updater.CheckForUpdateAsync();
            await updater.CheckForUpdateAsync();
        }
        finally
        {
            updater.Stop();
        }

        Assert.NotNull(tag);
        return toasts;
    }

    [Fact]
    public async Task ManifestNotice_IsShownOncePerId_EvenWhenTheVersionIsNotNewer()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-notice-once");

            var toasts = await CheckTwice(ManifestJson("0.0.1", Sha256Hex(new byte[] { 1 }), NoticeJson), "once");

            var shown = Assert.Single(toasts);
            Assert.Equal(OssNotice.Title, shown.Title);
            Assert.Contains("open source (Apache-2.0) and free", shown.Body);
            Assert.True(UpdateState.NoticeAlreadyShown("oss-2026-12"));
        }
    }

    [Fact]
    public async Task ManifestNotice_AnIdAlreadyShownByTheBuiltInNotice_IsNotShownAgain()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-notice-builtin");
            UpdateState.MarkNoticeShown(OssNotice.BuiltInId);

            var toasts = await CheckTwice(ManifestJson("0.0.1", Sha256Hex(new byte[] { 2 }), NoticeJson), "builtin");

            Assert.Empty(toasts);
        }
    }

    [Theory]
    [InlineData("{\"id\":\"\",\"text\":\"t\"}")]
    [InlineData("{\"id\":\"bad id!\",\"text\":\"t\"}")]
    [InlineData("{\"id\":\"ok\",\"text\":\"\"}")]
    [InlineData("{\"id\":\"ok\"}")]
    [InlineData("{\"id\":\"ok\",\"text\":\"line\\nbreak\"}")]
    public async Task ManifestNotice_InvalidFields_AreIgnored(string noticeJson)
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-notice-invalid");

            var toasts = await CheckTwice(ManifestJson("0.0.1", Sha256Hex(new byte[] { 3 }), noticeJson), "invalid");

            Assert.Empty(toasts);
        }
    }

    [Fact]
    public async Task ManifestNotice_WithoutAVersion_IsNeverShown_BecauseTheSignatureGateDidNotRun()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-notice-noversion");

            var toasts = await CheckTwice($"{{\"version\":\"\",\"notice\":{NoticeJson}}}", "noversion");

            Assert.Empty(toasts);
        }
    }

    [Fact]
    public async Task ManifestNotice_ARefusedSignature_ShowsNothing()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-notice-badsig");
            var toasts = new List<(string Title, string Body)>();
            var handler = new ScriptHandler();
            handler.Routes[LatestUrl] = () => Json(ManifestJson("0.0.1", Sha256Hex(new byte[] { 4 }), NoticeJson));
            ManifestGate refuse = (_, _, _) => Task.FromResult<string?>("signature refused");
            var updater = new Updater(
                () => null, () => { }, handler, manifestGate: refuse,
                showNoticeToast: (title, body) => toasts.Add((title, body)));
            try
            {
                await updater.CheckForUpdateAsync();
            }
            finally
            {
                updater.Stop();
            }

            Assert.Empty(toasts);
            Assert.False(UpdateState.NoticeAlreadyShown("oss-2026-12"));
        }
    }

    [Fact]
    public void BuiltInNotice_HasTheContractIdAndText_AndShowsOncePerId()
    {
        Assert.Equal("oss-2026-12", OssNotice.BuiltInId);
        Assert.Equal(
            "SigmaShake is now open source (Apache-2.0) and free. No license or subscription is needed. "
            + "Source and releases: https://github.com/sigmashakeinc/sigmashake",
            OssNotice.BuiltInText);

        var seen = new HashSet<string>();
        var shown = new List<string>();
        for (var i = 0; i < 3; i++)
        {
            OssNotice.ShowOnce(OssNotice.BuiltIn, seen.Contains, id => seen.Add(id), (_, body) => shown.Add(body));
        }

        Assert.Equal(new[] { OssNotice.BuiltInText }, shown);
    }

    [Fact]
    public void BuiltInNotice_ShowBuiltInOnce_PersistsTheIdInTheUpdateState()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("upd-notice-persist");
            var shown = new List<string>();

            Assert.False(UpdateState.NoticeAlreadyShown(OssNotice.BuiltInId));
            Assert.True(OssNotice.ShowBuiltInOnce((_, body) => shown.Add(body)));
            Assert.False(OssNotice.ShowBuiltInOnce((_, body) => shown.Add(body)));

            Assert.Single(shown);
            Assert.True(UpdateState.NoticeAlreadyShown(OssNotice.BuiltInId));
        }
    }

    [Fact]
    public void BuiltInNotice_AToastThatThrows_IsNotMarkedAsShown()
    {
        var seen = new HashSet<string>();

        Assert.Throws<InvalidOperationException>(() =>
            OssNotice.ShowOnce(
                OssNotice.BuiltIn,
                seen.Contains,
                id => seen.Add(id),
                (_, _) => throw new InvalidOperationException("toast")));

        Assert.Empty(seen);
    }

    [Theory]
    [InlineData("oss-2026-12", "text", true)]
    [InlineData("a.b-c_D1", "text", true)]
    [InlineData(null, "text", false)]
    [InlineData("", "text", false)]
    [InlineData("bad id", "text", false)]
    [InlineData("ok", null, false)]
    [InlineData("ok", "   ", false)]
    public void Validate_AcceptsOnlyASafeIdAndNonEmptyText(string? id, string? text, bool valid)
    {
        Assert.Equal(valid, OssNotice.Validate(id, text) is not null);
    }

    [Fact]
    public void Validate_RefusesAnOverlongIdOrText()
    {
        Assert.Null(OssNotice.Validate(new string('a', OssNotice.MaxIdLength + 1), "t"));
        Assert.NotNull(OssNotice.Validate(new string('a', OssNotice.MaxIdLength), "t"));
        Assert.Null(OssNotice.Validate("ok", new string('x', OssNotice.MaxTextLength + 1)));
        Assert.NotNull(OssNotice.Validate("ok", new string('x', OssNotice.MaxTextLength)));
    }
}
