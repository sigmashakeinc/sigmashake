using System;
using System.IO;
using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class SsgBuildInfoTests
{
    [Fact]
    public void Parse_ValidLine_ReadsAllFields()
    {
        var i = SsgBuildInfo.Parse("{\"version\":\"1.1.9-dev.f4a18e5493\",\"commit\":\"f4a18e5493\",\"commitUnix\":1781000000}\n");
        Assert.Equal("1.1.9-dev.f4a18e5493", i.Version);
        Assert.Equal("f4a18e5493", i.Commit);
        Assert.Equal(1781000000L, i.CommitUnix);
    }

    [Theory]
    [InlineData(null)]
    [InlineData("")]
    [InlineData("unknown flag: --build-info")]
    [InlineData("ssg version 1.1.8")]
    [InlineData("{not json")]
    [InlineData("[1,2]")]
    public void Parse_LegacyOrGarbage_IsUnknown(string? output)
    {
        Assert.Equal(0L, SsgBuildInfo.Parse(output).CommitUnix);
    }

    [Theory]
    [InlineData("{\"version\":\"1.1.8\"}")]
    [InlineData("{\"commitUnix\":-5}")]
    [InlineData("{\"commitUnix\":\"abc\"}")]
    [InlineData("{\"commitUnix\":1.5}")]
    public void Parse_MissingOrBadCommitUnix_IsZero(string output)
    {
        Assert.Equal(0L, SsgBuildInfo.Parse(output).CommitUnix);
    }

    [Fact]
    public void Parse_JsonLineAfterNoise_IsFound()
    {
        var i = SsgBuildInfo.Parse("warning: x\n{\"commitUnix\":42}\n");
        Assert.Equal(42L, i.CommitUnix);
    }

    [Theory]
    [InlineData(100L, 200L, false)]
    [InlineData(100L, 100L, false)]
    [InlineData(200L, 100L, true)]
    [InlineData(200L, 0L, true)]
    [InlineData(0L, 100L, false)]
    [InlineData(0L, 0L, false)]
    public void RefusesDowngrade_Table(long live, long target, bool expected)
    {
        Assert.Equal(expected, SsgBuildInfo.RefusesDowngrade(live, target));
    }

    [Fact]
    public void Cached_ReprobesOnlyWhenMtimeOrLengthChanges()
    {
        SsgBuildInfo.ClearCacheForTests();
        string dir = Path.Combine(Path.GetTempPath(), "ssg-buildinfo-" + Guid.NewGuid().ToString("N"));
        Directory.CreateDirectory(dir);
        try
        {
            string path = Path.Combine(dir, "ssg.exe");
            File.WriteAllText(path, "stub");
            int calls = 0;
            SsgBuildInfo Probe(string _) { calls++; return new SsgBuildInfo("v", "c", 10 + calls); }

            Assert.Equal(11L, SsgBuildInfo.Cached(path, Probe).CommitUnix);
            Assert.Equal(11L, SsgBuildInfo.Cached(path, Probe).CommitUnix);
            Assert.Equal(1, calls);

            File.WriteAllText(path, "stub-longer");
            Assert.Equal(12L, SsgBuildInfo.Cached(path, Probe).CommitUnix);
            Assert.Equal(2, calls);
        }
        finally
        {
            Directory.Delete(dir, recursive: true);
        }
    }

    [Fact]
    public void Cached_MissingFile_AlwaysProbes()
    {
        SsgBuildInfo.ClearCacheForTests();
        int calls = 0;
        SsgBuildInfo Probe(string _) { calls++; return SsgBuildInfo.Unknown; }
        string missing = Path.Combine(Path.GetTempPath(), "ssg-missing-" + Guid.NewGuid().ToString("N"), "ssg.exe");
        SsgBuildInfo.Cached(missing, Probe);
        SsgBuildInfo.Cached(missing, Probe);
        Assert.Equal(2, calls);
    }

    [Fact]
    public void Probe_MissingBinary_IsUnknown_NoThrow()
    {
        Assert.Equal(SsgBuildInfo.Unknown, SsgBuildInfo.Probe(Path.Combine(Path.GetTempPath(), "no-such-ssg.exe")));
    }
}
