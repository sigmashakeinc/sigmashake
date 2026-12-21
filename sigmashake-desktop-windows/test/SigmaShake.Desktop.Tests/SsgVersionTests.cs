using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class SsgVersionTests
{

    [Fact]
    public void Compare_HigherPatch_IsGreater()
    {
        Assert.True(SsgVersion.Compare("1.1.8", "1.1.6") > 0);
        Assert.True(SsgVersion.Compare("1.1.6", "1.1.8") < 0);
    }

    [Fact]
    public void Compare_BuildMetadata_DoesNotAffectMajorMinorPatchOrdering()
    {
        Assert.True(SsgVersion.Compare("1.1.8", "1.1.6+head.abc123") > 0);
    }

    [Fact]
    public void Compare_ReleaseBeatsDevPrerelease_AtSameTriple()
    {
        Assert.True(SsgVersion.Compare("1.1.6+head.abc123", "0.0.0-dev") > 0);
        Assert.True(SsgVersion.Compare("0.0.0-dev", "1.1.6+head.abc123") < 0);
    }

    [Fact]
    public void Compare_DevIsLowestAmongParseableVersions()
    {
        Assert.True(SsgVersion.Compare("0.0.0-dev", "0.0.1") < 0);
        Assert.True(SsgVersion.Compare("0.0.0-dev", "0.0.0") < 0);
    }

    [Fact]
    public void Compare_SameTripleDifferentPrerelease_ComparesOrdinally()
    {
        Assert.True(SsgVersion.Compare("1.2.0-alpha", "1.2.0-beta") < 0);
        Assert.True(SsgVersion.Compare("1.2.0-beta", "1.2.0-alpha") > 0);
    }

    [Fact]
    public void Compare_BuildMetadataAlone_IsEqualPrecedence()
    {
        Assert.Equal(0, SsgVersion.Compare("1.1.6+head.aaa", "1.1.6+head.bbb"));
    }

    [Fact]
    public void Compare_EqualStrings_AreEqual()
    {
        Assert.Equal(0, SsgVersion.Compare("1.1.8", "1.1.8"));
        Assert.Equal(0, SsgVersion.Compare("0.0.0-dev", "0.0.0-dev"));
        Assert.Equal(0, SsgVersion.Compare("1.1.6+head.x", "1.1.6+head.x"));
    }

    [Fact]
    public void Compare_BothNull_AreEqual()
    {
        Assert.Equal(0, SsgVersion.Compare(null, null));
    }

    [Fact]
    public void Compare_IdenticalUnparseableStrings_AreEqual()
    {
        Assert.Equal(0, SsgVersion.Compare("not-a-version", "not-a-version"));
    }

    [Fact]
    public void Compare_NullNeverOutranksAParseableVersion()
    {
        Assert.True(SsgVersion.Compare(null, "0.0.0-dev") < 0);
        Assert.True(SsgVersion.Compare("0.0.0-dev", null) > 0);
    }

    [Fact]
    public void Compare_EmptyOrGarbage_TreatedAsUnknown_LowerThanAnyParseableVersion()
    {
        Assert.True(SsgVersion.Compare("", "0.0.0-dev") < 0);
        Assert.True(SsgVersion.Compare("garbage", "1.1.8") < 0);
    }

    [Fact]
    public void Compare_DifferentUnparseableStrings_StillCompareEqual()
    {
        Assert.Equal(0, SsgVersion.Compare("garbage-a", "garbage-b"));
    }

    [Theory]
    [InlineData("1.1.8")]
    [InlineData("0.0.0-dev")]
    [InlineData("1.1.6+head.abc123")]
    [InlineData("1.1.6-dev+head.abc123")]
    public void IsParseable_ValidForms_ReturnTrue(string version)
    {
        Assert.True(SsgVersion.IsParseable(version));
    }

    [Theory]
    [InlineData(null)]
    [InlineData("")]
    [InlineData("   ")]
    [InlineData("v1.1.8")]
    [InlineData("1.1")]
    [InlineData("not-a-version")]
    public void IsParseable_InvalidForms_ReturnFalse(string? version)
    {
        Assert.False(SsgVersion.IsParseable(version));
    }
}
