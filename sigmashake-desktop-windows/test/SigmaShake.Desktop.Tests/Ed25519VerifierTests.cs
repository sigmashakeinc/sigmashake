using System;
using SigmaShake.Desktop.Update;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class Ed25519VerifierTests
{
    private const string Rfc1Public = "d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a";
    private const string Rfc1Signature =
        "e5564300c360ac729086e2cc806e828a84877f1eb8e5d974d873e065224901555fb8821590a33bacc61e39701cf9b46bd25bf5f0595bbe24655141438e7a100b";

    private const string Rfc2Public = "3d4017c3e843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c";
    private const string Rfc2Signature =
        "92a009a9f0d4cab8720e820b5f642540a2b27b5416503f8fb3762223ebdb69da085ac1e43e15996e458f3613d0f11d8c387b2eaeb4302aeeb00d291612bb0c00";

    private static readonly byte[] OrderL = Convert.FromHexString(
        "edd3f55c1a631258d69cf7a2def9de1400000000000000000000000000000010");

    private static byte[] Hex(string value) => Convert.FromHexString(value);

    [Fact]
    public void Rfc8032Test1_EmptyMessage_Verifies()
    {
        Assert.True(Ed25519Verifier.Verify(Hex(Rfc1Public), ReadOnlySpan<byte>.Empty, Hex(Rfc1Signature)));
    }

    [Fact]
    public void Rfc8032Test2_OneByteMessage_Verifies()
    {
        Assert.True(Ed25519Verifier.Verify(Hex(Rfc2Public), new byte[] { 0x72 }, Hex(Rfc2Signature)));
    }

    [Fact]
    public void OpensslSignature_OverManifestMessage_Verifies()
    {
        Assert.True(Ed25519Verifier.Verify(
            Hex(UpdateManifestSignatureFixtures.PublicKeyRaw),
            UpdateManifestSignatureFixtures.SignedMessage(),
            Hex(UpdateManifestSignatureFixtures.SignatureHex)));
    }

    [Fact]
    public void ChangedMessage_Fails()
    {
        Assert.False(Ed25519Verifier.Verify(Hex(Rfc2Public), new byte[] { 0x73 }, Hex(Rfc2Signature)));
    }

    [Fact]
    public void WrongPublicKey_Fails()
    {
        Assert.False(Ed25519Verifier.Verify(Hex(Rfc1Public), new byte[] { 0x72 }, Hex(Rfc2Signature)));
    }

    [Theory]
    [InlineData(0)]
    [InlineData(31)]
    [InlineData(32)]
    [InlineData(63)]
    public void FlippedSignatureByte_Fails(int index)
    {
        var signature = Hex(Rfc2Signature);
        signature[index] ^= 0x01;
        Assert.False(Ed25519Verifier.Verify(Hex(Rfc2Public), new byte[] { 0x72 }, signature));
    }

    [Fact]
    public void ScalarAtOrAboveGroupOrder_Fails()
    {
        var signature = Hex(Rfc2Signature);
        var carry = 0;
        for (var i = 0; i < 32; i++)
        {
            var sum = signature[32 + i] + OrderL[i] + carry;
            signature[32 + i] = (byte)(sum & 0xff);
            carry = sum >> 8;
        }
        Assert.False(Ed25519Verifier.Verify(Hex(Rfc2Public), new byte[] { 0x72 }, signature));
    }

    [Theory]
    [InlineData(0, 64)]
    [InlineData(31, 64)]
    [InlineData(33, 64)]
    [InlineData(32, 0)]
    [InlineData(32, 63)]
    [InlineData(32, 65)]
    public void WrongLengths_ReturnFalseAndDoNotThrow(int keyLength, int signatureLength)
    {
        Assert.False(Ed25519Verifier.Verify(
            new byte[keyLength], new byte[] { 0x72 }, new byte[signatureLength]));
    }

    [Fact]
    public void AllZeroInputs_ReturnFalse()
    {
        Assert.False(Ed25519Verifier.Verify(new byte[32], new byte[] { 0x72 }, new byte[64]));
    }

    [Fact]
    public void NonCanonicalPublicKey_ReturnsFalse()
    {
        var key = Hex("edffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f");
        Assert.False(Ed25519Verifier.Verify(key, new byte[] { 0x72 }, Hex(Rfc2Signature)));
    }
}
