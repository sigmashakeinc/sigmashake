using System;
using System.Collections.Generic;
using System.Net;
using System.Net.Http;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using SigmaShake.Desktop.Update;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class UpdateManifestSignatureTests
{
    private const string LatestUrl = "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest.json";

    private static readonly string SignatureUrl = UpdateManifestSignature.SignatureUrl(UpdateManifestSignatureFixtures.Version);

    private static Func<string, Task<byte[]?>> Fetch(byte[]? document, List<string>? requested = null) =>
        url =>
        {
            requested?.Add(url);
            return Task.FromResult(document);
        };

    private static Task<string?> Gate(
        string keyHex, byte[]? manifest, string version, byte[]? signatureDocument, List<string>? requested = null) =>
        UpdateManifestSignature.CreateGate(keyHex)(manifest ?? UpdateManifestSignatureFixtures.ManifestBytes(), version,
            Fetch(signatureDocument, requested));

    [Fact]
    public async Task ValidSignature_IsTrusted()
    {
        var refusal = await Gate(
            UpdateManifestSignatureFixtures.PublicKeySpkiHex, null, UpdateManifestSignatureFixtures.Version,
            UpdateManifestSignatureFixtures.SignatureDocument());
        Assert.Null(refusal);
    }

    [Fact]
    public async Task SignatureUrl_IsPerVersionAndFetchedOnce()
    {
        var requested = new List<string>();
        await Gate(
            UpdateManifestSignatureFixtures.PublicKeySpkiHex, null, UpdateManifestSignatureFixtures.Version,
            UpdateManifestSignatureFixtures.SignatureDocument(), requested);
        Assert.Equal(new[] { "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest-99.1.0.sig.json" }, requested);
    }

    [Theory]
    [InlineData("")]
    [InlineData("   ")]
    [InlineData("not-hex")]
    [InlineData("302a300506032b6570032100")]
    [InlineData("302a300506032b6571032100bdf8ee7b80c366f253166850fd50bcc93438cf44bf34e4c25a43786dbb90643c")]
    public async Task BadOrEmptyEmbeddedKey_RefusesWithoutNetwork(string keyHex)
    {
        var requested = new List<string>();
        var refusal = await Gate(
            keyHex, null, UpdateManifestSignatureFixtures.Version,
            UpdateManifestSignatureFixtures.SignatureDocument(), requested);
        Assert.NotNull(refusal);
        Assert.Empty(requested);
    }

    [Fact]
    public void ProductionKeyConstant_IsEmptyOrAValidSpkiKey()
    {
        var key = UpdateSigningKey.PublicKeySpkiHex;
        if (key.Length == 0) return;
        Assert.True(UpdateManifestSignature.TryParsePublicKey(key, out _, out var error), error);
    }

    [Fact]
    public async Task MissingSignature_Refuses()
    {
        var refusal = await Gate(
            UpdateManifestSignatureFixtures.PublicKeySpkiHex, null, UpdateManifestSignatureFixtures.Version, null);
        Assert.NotNull(refusal);
        Assert.Contains("missing", refusal);
    }

    [Fact]
    public async Task EmptySignatureDocument_Refuses()
    {
        var refusal = await Gate(
            UpdateManifestSignatureFixtures.PublicKeySpkiHex, null, UpdateManifestSignatureFixtures.Version,
            Array.Empty<byte>());
        Assert.NotNull(refusal);
    }

    [Fact]
    public async Task OversizedSignatureDocument_Refuses()
    {
        var refusal = await Gate(
            UpdateManifestSignatureFixtures.PublicKeySpkiHex, null, UpdateManifestSignatureFixtures.Version,
            new byte[32 * 1024]);
        Assert.NotNull(refusal);
    }

    [Fact]
    public async Task MalformedJson_Refuses()
    {
        var refusal = await Gate(
            UpdateManifestSignatureFixtures.PublicKeySpkiHex, null, UpdateManifestSignatureFixtures.Version,
            Encoding.UTF8.GetBytes("{not json"));
        Assert.NotNull(refusal);
    }

    [Fact]
    public async Task FetchThrows_Refuses()
    {
        var gate = UpdateManifestSignature.CreateGate(UpdateManifestSignatureFixtures.PublicKeySpkiHex);
        var refusal = await gate(
            UpdateManifestSignatureFixtures.ManifestBytes(), UpdateManifestSignatureFixtures.Version,
            _ => throw new HttpRequestException("boom"));
        Assert.NotNull(refusal);
    }

    [Theory]
    [InlineData("1.2")]
    [InlineData("1.2.3-rc.1")]
    [InlineData("v1.2.3")]
    [InlineData("1.2.3/../../x")]
    [InlineData("")]
    public async Task NonStrictVersion_RefusesBeforeAnyNetworkRequest(string version)
    {
        var requested = new List<string>();
        var refusal = await Gate(
            UpdateManifestSignatureFixtures.PublicKeySpkiHex, null, version,
            UpdateManifestSignatureFixtures.SignatureDocument(), requested);
        Assert.NotNull(refusal);
        Assert.Empty(requested);
    }

    [Fact]
    public async Task ChangedManifestBytes_Refuses()
    {
        var tampered = Encoding.UTF8.GetBytes(
            Encoding.UTF8.GetString(UpdateManifestSignatureFixtures.ManifestBytes())
                .Replace("SigmaShakeDesktop-Setup-99.1.0.exe", "evil.exe"));
        var refusal = await Gate(
            UpdateManifestSignatureFixtures.PublicKeySpkiHex, tampered, UpdateManifestSignatureFixtures.Version,
            UpdateManifestSignatureFixtures.SignatureDocument());
        Assert.NotNull(refusal);
        Assert.Contains("changed after signing", refusal);
    }

    [Fact]
    public async Task TrailingWhitespaceInManifest_Refuses()
    {
        var padded = Encoding.UTF8.GetBytes(
            Encoding.UTF8.GetString(UpdateManifestSignatureFixtures.ManifestBytes()) + "\n");
        var refusal = await Gate(
            UpdateManifestSignatureFixtures.PublicKeySpkiHex, padded, UpdateManifestSignatureFixtures.Version,
            UpdateManifestSignatureFixtures.SignatureDocument());
        Assert.NotNull(refusal);
    }

    [Fact]
    public async Task FlippedSignatureByte_Refuses()
    {
        var sig = UpdateManifestSignatureFixtures.SignatureHex;
        var flipped = (sig[0] == '0' ? "1" : "0") + sig.Substring(1);
        var refusal = await Gate(
            UpdateManifestSignatureFixtures.PublicKeySpkiHex, null, UpdateManifestSignatureFixtures.Version,
            UpdateManifestSignatureFixtures.SignatureDocument(signature: flipped));
        Assert.NotNull(refusal);
        Assert.Contains("not valid", refusal);
    }

    [Fact]
    public async Task SignatureFromAnotherKey_Refuses()
    {
        var refusal = await Gate(
            UpdateManifestSignatureFixtures.OtherPublicKeySpkiHex, null, UpdateManifestSignatureFixtures.Version,
            UpdateManifestSignatureFixtures.SignatureDocument());
        Assert.NotNull(refusal);
    }

    [Fact]
    public async Task SignedVersionDiffersFromManifestVersion_Refuses()
    {
        var refusal = await Gate(
            UpdateManifestSignatureFixtures.PublicKeySpkiHex, null, UpdateManifestSignatureFixtures.Version,
            UpdateManifestSignatureFixtures.SignatureDocument(version: "99.0.9"));
        Assert.NotNull(refusal);
    }

    [Fact]
    public async Task WrongPlatform_Refuses()
    {
        var refusal = await Gate(
            UpdateManifestSignatureFixtures.PublicKeySpkiHex, null, UpdateManifestSignatureFixtures.Version,
            UpdateManifestSignatureFixtures.SignatureDocument(platform: "linux-x64"));
        Assert.NotNull(refusal);
    }

    [Fact]
    public async Task SignedHashSwapped_Refuses()
    {
        var refusal = await Gate(
            UpdateManifestSignatureFixtures.PublicKeySpkiHex, null, UpdateManifestSignatureFixtures.Version,
            UpdateManifestSignatureFixtures.SignatureDocument(sha256: new string('0', 64)));
        Assert.NotNull(refusal);
    }

    [Theory]
    [InlineData(2, 1)]
    [InlineData(1, 2)]
    [InlineData(0, 0)]
    public async Task UnsupportedSchema_Refuses(int schema, int manifestSchema)
    {
        var refusal = await Gate(
            UpdateManifestSignatureFixtures.PublicKeySpkiHex, null, UpdateManifestSignatureFixtures.Version,
            UpdateManifestSignatureFixtures.SignatureDocument(schema: schema, manifestSchema: manifestSchema));
        Assert.NotNull(refusal);
    }

    [Theory]
    [InlineData("")]
    [InlineData("abcd")]
    [InlineData("zz6f1f81e936a1afdfe69265872f99b965af453009aeb747ce6409ab38caeae10635b0632703525327f6b5145af53941142da115457fccaa3d73f1c389eed50d")]
    public async Task MalformedSignatureHex_Refuses(string signatureHex)
    {
        var refusal = await Gate(
            UpdateManifestSignatureFixtures.PublicKeySpkiHex, null, UpdateManifestSignatureFixtures.Version,
            UpdateManifestSignatureFixtures.SignatureDocument(signature: signatureHex));
        Assert.NotNull(refusal);
    }

    private sealed class SigningHandler : HttpMessageHandler
    {
        public byte[] LatestBody { get; set; } = UpdateManifestSignatureFixtures.ManifestBytes();
        public byte[]? SignatureBody { get; set; }
        public HttpStatusCode SignatureStatus { get; set; } = HttpStatusCode.OK;

        protected override Task<HttpResponseMessage> SendAsync(
            HttpRequestMessage request, CancellationToken cancellationToken)
        {
            var uri = request.RequestUri!.AbsoluteUri;
            var path = request.RequestUri!.AbsolutePath;

            if (path.EndsWith("/api/notify-desktop-update", StringComparison.Ordinal))
                return Task.FromResult(new HttpResponseMessage(HttpStatusCode.OK));

            if (string.Equals(uri, LatestUrl, StringComparison.Ordinal))
                return Task.FromResult(new HttpResponseMessage(HttpStatusCode.OK)
                {
                    Content = new ByteArrayContent(LatestBody),
                });

            if (string.Equals(uri, SignatureUrl, StringComparison.Ordinal))
            {
                var resp = new HttpResponseMessage(SignatureStatus);
                if (SignatureStatus == HttpStatusCode.OK)
                    resp.Content = new ByteArrayContent(SignatureBody ?? Array.Empty<byte>());
                return Task.FromResult(resp);
            }

            return Task.FromResult(new HttpResponseMessage(HttpStatusCode.NotFound));
        }
    }

    private static bool CheckIsReady(SigningHandler handler, string keyHex, out string? pendingVersion)
    {
        using (TestEnv.EnterGate())
        {
            using var home = new TempHomeScope("upd-sig");
            var updater = new Updater(
                () => null, () => { }, handler,
                manifestGate: UpdateManifestSignature.CreateGate(keyHex));
            try
            {
                updater.CheckForUpdateAsync().GetAwaiter().GetResult();
                pendingVersion = updater.PendingVersion;
                return updater.UpdateReadyToApply;
            }
            finally
            {
                updater.Stop();
            }
        }
    }

    [Fact]
    public void Updater_SignedManifest_OffersTheUpdate()
    {
        using var handler = new SigningHandler { SignatureBody = UpdateManifestSignatureFixtures.SignatureDocument() };
        Assert.True(CheckIsReady(handler, UpdateManifestSignatureFixtures.PublicKeySpkiHex, out var version));
        Assert.Equal("99.1.0", version);
    }

    [Fact]
    public void Updater_UnsignedManifest_IsRefused()
    {
        using var handler = new SigningHandler { SignatureStatus = HttpStatusCode.NotFound };
        Assert.False(CheckIsReady(handler, UpdateManifestSignatureFixtures.PublicKeySpkiHex, out var version));
        Assert.Null(version);
    }

    [Fact]
    public void Updater_BadSignature_IsRefused()
    {
        using var handler = new SigningHandler
        {
            SignatureBody = UpdateManifestSignatureFixtures.SignatureDocument(signature: new string('0', 128)),
        };
        Assert.False(CheckIsReady(handler, UpdateManifestSignatureFixtures.PublicKeySpkiHex, out _));
    }

    [Fact]
    public void Updater_TamperedManifest_IsRefused()
    {
        using var handler = new SigningHandler
        {
            LatestBody = Encoding.UTF8.GetBytes(
                Encoding.UTF8.GetString(UpdateManifestSignatureFixtures.ManifestBytes()).Replace("test", "evil")),
            SignatureBody = UpdateManifestSignatureFixtures.SignatureDocument(),
        };
        Assert.False(CheckIsReady(handler, UpdateManifestSignatureFixtures.PublicKeySpkiHex, out _));
    }

    [Fact]
    public void Updater_EmptyEmbeddedKey_RefusesEvenAValidSignature()
    {
        using var handler = new SigningHandler { SignatureBody = UpdateManifestSignatureFixtures.SignatureDocument() };
        Assert.False(CheckIsReady(handler, "", out _));
    }

    [Fact]
    public async Task EmbeddedKeyGate_RefusesAFixtureSignedManifest()
    {
        var refusal = await Gate(
            UpdateSigningKey.PublicKeySpkiHex, null, UpdateManifestSignatureFixtures.Version,
            UpdateManifestSignatureFixtures.SignatureDocument());
        Assert.NotNull(refusal);
    }

    [Fact]
    public void ProductionKey_IsNotTheFixtureKey()
    {
        Assert.NotEqual(UpdateManifestSignatureFixtures.PublicKeySpkiHex, UpdateSigningKey.PublicKeySpkiHex);
        Assert.NotEqual(UpdateManifestSignatureFixtures.OtherPublicKeySpkiHex, UpdateSigningKey.PublicKeySpkiHex);
    }

    [Fact]
    public async Task Updater_DefaultGate_RefusesAFixtureSignedManifest()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("upd-sig-default");
            using var handler = new SigningHandler { SignatureBody = UpdateManifestSignatureFixtures.SignatureDocument() };
            var updater = new Updater(() => null, () => { }, handler);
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
}
