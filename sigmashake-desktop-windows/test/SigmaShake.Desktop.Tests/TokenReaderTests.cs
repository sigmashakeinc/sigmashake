using System;
using System.IO;
using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class TokenReaderTests
{
    private const string TokenFileName = "dashboard.token";

    private static void WriteTokenFile(TempHomeScope home, string contents, DateTime? mtimeUtc = null)
    {
        var path = home.Path(TokenFileName);
        File.WriteAllText(path, contents);
        File.SetLastWriteTimeUtc(
            path,
            mtimeUtc ?? new DateTime(2024, 1, 1, 0, 0, 0, DateTimeKind.Utc).AddTicks(Environment.TickCount64));
    }

    [Fact]
    public void ReadToken_MissingFile_ReturnsEmpty()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-missing");
            Assert.Equal("", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_MissingFile_DoesNotCacheMiss_PicksUpLaterToken()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-miss-then-create");

            Assert.Equal("", TokenReader.ReadToken());

            WriteTokenFile(home, "{\"token\":\"later-token\"}");
            Assert.Equal("later-token", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_JsonObjectWithStringToken_ReturnsToken()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-json");
            WriteTokenFile(home, "{\"token\":\"abc-123-uuid\"}");

            Assert.Equal("abc-123-uuid", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_JsonObjectWithExtraFields_ReturnsToken()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-json-extra");
            WriteTokenFile(home, "{\"token\":\"with-extras\",\"port\":5599,\"ts\":1}");

            Assert.Equal("with-extras", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_JsonObjectWithEmptyStringToken_ReturnsEmpty()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-json-empty");
            WriteTokenFile(home, "{\"token\":\"\"}");

            Assert.Equal("", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_JsonObjectWithNullToken_ReturnsEmpty()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-json-null");
            WriteTokenFile(home, "{\"token\":null}");

            Assert.Equal("", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_JsonObjectWithNonStringToken_ReturnsEmpty()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-json-numeric");
            WriteTokenFile(home, "{\"token\":12345}");

            Assert.Equal("", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_JsonObjectWithoutTokenProperty_ReturnsEmpty()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-json-notoken");
            WriteTokenFile(home, "{\"port\":5599}");

            Assert.Equal("", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_EmptyJsonObject_ReturnsEmpty()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-json-emptyobj");
            WriteTokenFile(home, "{}");

            Assert.Equal("", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_LegacyRawUuid_ReturnsRaw()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-legacy");
            WriteTokenFile(home, "550e8400-e29b-41d4-a716-446655440000");

            Assert.Equal("550e8400-e29b-41d4-a716-446655440000", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_LegacyRaw_IsTrimmed()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-legacy-trim");
            WriteTokenFile(home, "  raw-token-padded  \n");

            Assert.Equal("raw-token-padded", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_BareJsonQuotedString_FallsThroughToRaw()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-json-scalar-str");
            WriteTokenFile(home, "\"quoted-scalar\"");

            Assert.Equal("\"quoted-scalar\"", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_BareJsonNumber_FallsThroughToRaw()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-json-scalar-num");
            WriteTokenFile(home, "42");

            Assert.Equal("42", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_MalformedJson_ReturnsRawGracefully()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-malformed");
            WriteTokenFile(home, "{not valid json");

            Assert.Equal("{not valid json", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_EmptyFile_ReturnsEmpty()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-emptyfile");
            WriteTokenFile(home, "");

            Assert.Equal("", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_WhitespaceOnlyFile_ReturnsEmpty()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-whitespace");
            WriteTokenFile(home, "   \r\n\t  ");

            Assert.Equal("", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_SameMtime_ReturnsCachedValue_IgnoringContentChange()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-cache-stale");
            var path = home.Path(TokenFileName);
            var pinnedMtime = new DateTime(2024, 6, 1, 12, 0, 0, DateTimeKind.Utc);

            WriteTokenFile(home, "{\"token\":\"first\"}", pinnedMtime);
            Assert.Equal("first", TokenReader.ReadToken());

            File.WriteAllText(path, "{\"token\":\"second\"}");
            File.SetLastWriteTimeUtc(path, pinnedMtime);

            Assert.Equal("first", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_ChangedMtime_ReReadsUpdatedValue()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-cache-refresh");
            var path = home.Path(TokenFileName);

            WriteTokenFile(home, "{\"token\":\"old-token\"}", new DateTime(2024, 6, 1, 12, 0, 0, DateTimeKind.Utc));
            Assert.Equal("old-token", TokenReader.ReadToken());

            File.WriteAllText(path, "{\"token\":\"new-token\"}");
            File.SetLastWriteTimeUtc(path, new DateTime(2024, 6, 1, 12, 5, 0, DateTimeKind.Utc));

            Assert.Equal("new-token", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_RepeatedCalls_AreStable()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-stable");
            WriteTokenFile(home, "{\"token\":\"steady\"}", new DateTime(2024, 7, 1, 0, 0, 0, DateTimeKind.Utc));

            Assert.Equal("steady", TokenReader.ReadToken());
            Assert.Equal("steady", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_FileDeletedAfterCache_ResetsToEmpty()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-delete-resets");
            var path = home.Path(TokenFileName);

            WriteTokenFile(home, "{\"token\":\"present\"}", new DateTime(2024, 8, 1, 0, 0, 0, DateTimeKind.Utc));
            Assert.Equal("present", TokenReader.ReadToken());

            File.Delete(path);
            Assert.Equal("", TokenReader.ReadToken());

            WriteTokenFile(home, "{\"token\":\"recreated\"}", new DateTime(2024, 8, 1, 0, 5, 0, DateTimeKind.Utc));
            Assert.Equal("recreated", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void ReadToken_TransitionsBetweenJsonAndLegacyForms_OnMtimeChange()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("token-form-switch");
            var path = home.Path(TokenFileName);

            WriteTokenFile(home, "raw-legacy", new DateTime(2024, 9, 1, 0, 0, 0, DateTimeKind.Utc));
            Assert.Equal("raw-legacy", TokenReader.ReadToken());

            File.WriteAllText(path, "{\"token\":\"json-upgraded\"}");
            File.SetLastWriteTimeUtc(path, new DateTime(2024, 9, 1, 0, 10, 0, DateTimeKind.Utc));
            Assert.Equal("json-upgraded", TokenReader.ReadToken());
        }
    }
}
