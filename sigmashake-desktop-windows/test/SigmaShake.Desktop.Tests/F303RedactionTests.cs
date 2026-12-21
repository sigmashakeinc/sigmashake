using System.Diagnostics;
using System.Text;
using System.Text.RegularExpressions;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class F303RedactionTests
{
    private const string S = "S3CRETabcd1234";
    private const string L = "LIC-9f8e7d6c";
    private const string J = "eyJ" + "fakeHeaderExample.eyJ" + "fakePayloadExample.fakeSignatureExample";
    private const string W = "pässwörd";

    private const int Cap = 8192;
    private const string Marker = " [line truncated]";

    public static TheoryData<int, string, string> Table() => new()
    {
        { 1, $"Authorization: Bearer {S}", "Authorization: Bearer [redacted]" },
        { 2, $"Authorization=Bearer {S}", "Authorization=[redacted] [redacted]" },
        { 3, $"{{\"token\":\"{S}\"}}", "{\"token\":\"[redacted]\"}" },
        { 4, $"{{\"api_key\": \"{S}\"}}", "{\"api_key\": \"[redacted]\"}" },
        { 5, $"got {J} back", "got [redacted-jwt] back" },
        { 6, $"token={S}", "token=[redacted]" },
        { 7, $"password={S}", "password=[redacted]" },
        { 8, $"license={L}", "license=[redacted]" },
        { 9, $"sigmashake://activate?license={J}", "sigmashake://activate?license=[redacted]" },
        { 10, $"key={S}", "key=[redacted]" },
        { 11, $"http://127.0.0.1:5599/?token={S}&x=1", "http://127.0.0.1:5599/?token=[redacted]&x=1" },
        {
            12,
            $"GET /?token={S} Authorization: Bearer {S} {{\"api_key\":\"{S}\"}} {J}",
            "GET /?token=[redacted] Authorization: Bearer [redacted] {\"api_key\":\"[redacted]\"} [redacted-jwt]"
        },
        { 13, "ssg serve listening on 127.0.0.1:5599 pid=4242", "ssg serve listening on 127.0.0.1:5599 pid=4242" },
        { 14, $"SSG_TOKEN={S}", "SSG_TOKEN=[redacted]" },
        { 15, $"session_token={S}", "session_token=[redacted]" },
        { 16, $"args --install-token={S}", "args --install-token=[redacted]" },
        { 17, $"args=[--token={S}]", "args=[--token=[redacted]" },
        { 18, $"a=1,token={S}", "a=1,token=[redacted]" },
        { 19, $"msg=x token=\"{S}\"", "msg=x token=[redacted]" },
        { 20, "token= next", "token= next" },
        { 21, $"token={S}<br>", "token=[redacted]<br>" },
        { 22, $"license_key={S}", "license_key=[redacted]" },
        { 23, $"X-Api-Key={S}", "X-Api-Key=[redacted]" },
        { 24, $"{{\"github_token\":\"{S}\"}}", "{\"github_token\":\"[redacted]\"}" },
        { 25, $"Authorization=\"Bearer {S}\"", "Authorization=[redacted]" },
        { 26, "{\"token\":12345678}", "{\"token\":\"[redacted]\"}" },
        { 27, $"token=\"{S}", "token=[redacted]" },
        { 28, $"{{\"password\":\"ab\\\"cd {S}\",\"user\":\"bob\"}}", "{\"password\":\"[redacted]\",\"user\":\"bob\"}" },
        { 29, $"Proxy-Authorization=Bearer {S}", "Proxy-Authorization=[redacted] [redacted]" },
        { 30, $"refresh_token={S}&id_token={L}", "refresh_token=[redacted]&id_token=[redacted]" },
        { 31, $"client_secret={S}", "client_secret=[redacted]" },
        { 32, "eyJfakeHeaderExample.eyJfakePayloadExample", "[redacted-jwt]" },
        { 33, $"token='{S}'", "token=[redacted]" },
        { 34, $"Cookie: session_token={S}; other=1", "Cookie: session_token=[redacted] other=1" },
        { 35, "Authorization: Bearer [redacted] token=[redacted]", "Authorization: Bearer [redacted] token=[redacted]" },
        { 36, "", "" },
        { 37, $"tokens={S}", "tokens=[redacted]" },
        { 38, $"secret_value={S}", "secret_value=[redacted]" },
        { 39, $"password1={S}", "password1=[redacted]" },
        { 40, $"tokenValue={S}", "tokenValue=[redacted]" },
        { 41, $"privateKeyPem={S}", "privateKeyPem=[redacted]" },
        { 42, $"X-Auth-Token-Value={S}", "X-Auth-Token-Value=[redacted]" },
        { 43, $"client_secret_b64={S}", "client_secret_b64=[redacted]" },
        { 44, $"authToken2={S}", "authToken2=[redacted]" },
        { 45, $"password_hash={S}", "password_hash=[redacted]" },
        { 46, $"api_key_v2={S}", "api_key_v2=[redacted]" },
        { 47, $"{{\"tokens\":\"{S}\"}}", "{\"tokens\":\"[redacted]\"}" },
        { 48, $"{{\"secret_value\":\"{S}\"}}", "{\"secret_value\":\"[redacted]\"}" },
        { 49, $"éBearer {S}", "éBearer [redacted]" },
        { 50, $"éToken={S}", "éToken=[redacted]" },
        { 51, $"token={W}", "token=[redacted]" },
        { 52, $"{{\"token\":\"{W}\"}}", "{\"token\":\"[redacted]\"}" },
        { 53, $"Authorization:\tBearer\t{S}", "Authorization:\tBearer\t[redacted]" },
        { 54, $"À{J}", "À[redacted-jwt]" },
        { 55, $"étokens={S}", "étokens=[redacted]" },
        { 56, $"KBearer {S}", "KBearer [redacted]" },
        { 57, $"ſBearer {S}", "ſBearer [redacted]" },
        { 58, $"toKen={S}", "toKen=[redacted]" },
        { 59, $"ſecret={S}", "ſecret=[redacted]" },
        { 60, $"xİtoken={S}", "xİtoken=[redacted]" },
        { 61, $"token={S}\npassword={L}", "token=[redacted]\npassword=[redacted]" },
        { 62, $"token={S}\r\nsecret={L}\r\n", "token=[redacted]\nsecret=[redacted]\n" },

        { 63, "Bearer abc", "Bearer [redacted]" },
        { 64, "Authorization: Bearer x1", "Authorization: Bearer [redacted]" },
        { 65, "Authorization: Basic dXNlcjpwYXNz", "Authorization: Basic [redacted]" },
        { 66, "Proxy-Authorization: basic dXNlcjpwYXNz", "Proxy-Authorization: basic [redacted]" },
        { 67, "Authorization=Basic dXNlcjpwYXNz", "Authorization=[redacted]" },
        { 68, "Authorization=Basic x", "Authorization=[redacted]" },
        { 69, $"token: {S}", "token: [redacted]" },
        { 70, $"api_key:{S}", "api_key:[redacted]" },
        { 71, $"X-Api-Key: {S}", "X-Api-Key: [redacted]" },
        { 72, $"X-SigmaShake-Token: {S}", "X-SigmaShake-Token: [redacted]" },
        { 73, $"Authorization: {S}", "Authorization: [redacted]" },
        { 74, $"  client_secret: '{S}'", "  client_secret: [redacted]" },
        { 75, $"license: {L}", "license: [redacted]" },
        { 76, $"token: {J}", "token: [redacted]" },
        { 77, "password=correct horse battery", "password=[redacted]" },
        { 78, "password=a b reason=expired", "password=[redacted] reason=expired" },
        { 79, "client_secret=abc def&x=1", "client_secret=[redacted]&x=1" },
        { 80, "password: correct horse battery", "password: [redacted]" },
        { 81, $"x token={S} y", "x token=[redacted] y" },
        { 82, $"token_for_the_dashboard_session_v2={S}", "token_for_the_dashboard_session_v2=[redacted]" },
        { 83, $"{{\"secret_for_the_dashboard_session\":\"{S}\"}}", "{\"secret_for_the_dashboard_session\":\"[redacted]\"}" },
        { 84, $"secret_wört={S}", "secret_wört=[redacted]" },
        { 85, $"{{\"pässword_token\":\"{S}\"}}", "{\"pässword_token\":\"[redacted]\"}" },
        { 86, "the bearer of the news", "the bearer [redacted] the news" },
        { 87, "auth: ok", "auth: [redacted]" },
        { 88, "using basic mode", "using basic mode" },
        { 89, "LicenseGate: license.jwt exp=1750000000 is in the past", "LicenseGate: license.jwt exp=1750000000 is in the past" },
        { 90, "DashboardToken: refreshed (port=5599)", "DashboardToken: refreshed (port=5599)" },
        { 91, "signInWithToken: blocked on MAS", "signInWithToken: blocked on MAS" },
        { 92, $"login failed: password=\"ab\n{S}\" retry", "login failed: password=[redacted]\n[redacted] retry" },
        { 93, $"{{\"token\":\"ab\n{S}\"}}", "{\"token\":\"[redacted]\"\n[redacted]}" },
        { 94, $"token='ab\ncd\n{S}' x", "token=[redacted]\n[redacted]\n[redacted] x" },
        { 95, $"token: \"ab\n{S}\"", "token: [redacted]\n[redacted]" },
        { 96, $"{{\"token\":\"ab\\\"\n{S}\\\"cd\"}}", "{\"token\":\"[redacted]\"\n[redacted]}" },
    };

    [Theory]
    [MemberData(nameof(Table))]
    public void F303_TableRow_GivesTheExactOutput_LeavesNoSecret_AndIsIdempotent(int row, string input, string expected)
    {
        string actual = Logging.Redact(input);

        Assert.True(expected == actual, $"row {row}: expected [{expected}] but got [{actual}]");
        Assert.DoesNotContain(S, actual, StringComparison.Ordinal);
        Assert.DoesNotContain(L, actual, StringComparison.Ordinal);
        Assert.DoesNotContain(J, actual, StringComparison.Ordinal);
        Assert.DoesNotContain(W, actual, StringComparison.Ordinal);
        Assert.Equal(actual, Logging.Redact(actual));
    }

    [Fact]
    public void F303_TheTableHasNinetySixRows()
    {
        Assert.Equal(96, Table().Count);
    }

    [Fact]
    public void F303_C6_AnOpenQuoteDoesNotSwallowTheMarker()
    {
        string input = "x token=\"" + new string('a', 9000);

        string actual = Logging.Redact(input);

        Assert.Equal("x token=[redacted]" + Marker, actual);
    }

    [Fact]
    public void F303_C9_ACrashTraceOf400LinesIsNotCut_AndTheLastLineIsRedacted()
    {
        var lines = new List<string>();
        for (int i = 0; i < 400; i++)
        {
            lines.Add($"frame {i:D4} at module.function+0x1f");
        }
        string input = string.Join("\n", lines) + $"\ntoken={S}";
        string expected = string.Join("\n", lines) + "\ntoken=[redacted]";

        string actual = Logging.Redact(input);

        Assert.Equal(14020, Utf8(input));
        Assert.Equal(14016, Utf8(actual));
        Assert.Equal(expected, actual);
        Assert.DoesNotContain("[line truncated]", actual, StringComparison.Ordinal);
    }

    [Fact]
    public void F303_C10_OnlyTheLongLineOfAMessageIsCut()
    {
        string actual = Logging.Redact("ok line\n" + new string('a', 9000) + "\nnext");

        Assert.Equal("ok line\n" + new string('a', Cap) + Marker + "\nnext", actual);
    }

    [Fact]
    public void F303_G5_AQuotedValueThatSpansLinesMasksThePartOnTheNextLine()
    {
        Assert.Equal(
            "login failed: password=[redacted]\n[redacted] retry",
            Logging.Redact($"login failed: password=\"ab\n{S}\" retry"));
        Assert.Equal(
            "{\"token\":\"[redacted]\"\n[redacted]}",
            Logging.Redact($"{{\"token\":\"ab\n{S}\"}}"));
    }

    [Fact]
    public void F303_CarryStopsAfter64Lines()
    {
        string input = "token=\"\n" + string.Join("\n", Enumerable.Repeat("S", 70));

        string actual = Logging.Redact(input);

        string expected = "token=[redacted]\n"
            + string.Join("\n", Enumerable.Repeat("[redacted]", 64)) + "\n"
            + string.Join("\n", Enumerable.Repeat("S", 6));
        Assert.Equal(expected, actual);
    }

    [Fact]
    public void F303_C7_TheCutBacksUpToTheSpaceBeforeACredentialWordRun()
    {
        string input = new string('x', 8100) + " " + string.Concat(Enumerable.Repeat("secretword", 30));

        string actual = Logging.Redact(input);

        Assert.Equal(new string('x', 8100) + Marker, actual);
    }

    [Fact]
    public void F303_C8_ACutInsideATwoByteCharacterGivesOneReplacementCharacter()
    {
        string input = new string('a', Cap - 1) + "é" + new string('a', 50);

        string actual = Logging.Redact(input);

        Assert.Equal(new string('a', Cap - 1) + "�" + Marker, actual);
    }

    private static int Utf8(string s) => Encoding.UTF8.GetByteCount(s);

    [Fact]
    public void F303_C1_ALongLineKeepsThe8KibPrefixThenTheMarker_AndTheTailSecretIsGone()
    {
        string input = new string('a', 64 * 1024) + $"token={S}";

        string actual = Logging.Redact(input);

        Assert.Equal(new string('a', Cap) + Marker, actual);
        Assert.True(Utf8(actual) <= Cap + 17);
        Assert.DoesNotContain(S, actual, StringComparison.Ordinal);
    }

    [Fact]
    public void F303_C2_ASecretAtTheStartIsRedacted_AndTheOutputStaysUnderTheCap()
    {
        string input = $"token={S}" + new string('a', 64 * 1024);

        string actual = Logging.Redact(input);

        Assert.StartsWith("token=[redacted]", actual, StringComparison.Ordinal);
        Assert.DoesNotContain(S, actual, StringComparison.Ordinal);
        Assert.EndsWith(Marker, actual, StringComparison.Ordinal);
        Assert.True(Utf8(actual) <= Cap + 17);
    }

    [Fact]
    public void F303_C3_ALineOfExactly8192BytesIsUnchanged()
    {
        string input = new string('a', Cap);

        Assert.Equal(input, Logging.Redact(input));
    }

    [Fact]
    public void F303_C4_ALineOf8193BytesGetsTheMarker()
    {
        string actual = Logging.Redact(new string('a', Cap + 1));

        Assert.Equal(new string('a', Cap) + Marker, actual);
    }

    [Fact]
    public void F303_Cap_ACutMovesBackToTheLastSpaceInTheLast256Bytes()
    {
        string input = new string('a', 8100) + " " + new string('b', 2000);

        string actual = Logging.Redact(input);

        Assert.Equal(new string('a', 8100) + Marker, actual);
    }

    [Fact]
    public void F303_Cap_ASpaceBeforeTheLast256BytesDoesNotMoveTheCut()
    {
        string input = new string('a', 100) + " " + new string('b', 9000);

        string actual = Logging.Redact(input);

        Assert.Equal(new string('a', 100) + " " + new string('b', Cap - 101) + Marker, actual);
    }

    [Fact]
    public void F303_Cap_ACutInsideAMultiByteCharacterGivesTheReplacementCharacter()
    {
        string input = new string('a', Cap - 1) + "€" + new string('a', 100);

        string actual = Logging.Redact(input);

        Assert.Equal(new string('a', Cap - 1) + "�" + Marker, actual);
    }

    [Fact]
    public void F303_Cap_ACutTokenThatTheCapMadeShorterIsStillRedacted()
    {
        string input = new string('a', Cap - 300) + " eyJfakeHeaderExample.eyJ" + new string('x', 400) + ".fakeSignatureExample";

        string actual = Logging.Redact(input);

        Assert.DoesNotContain("eyJfakeHeaderExample", actual, StringComparison.Ordinal);
        Assert.EndsWith("[redacted-jwt]" + Marker, actual, StringComparison.Ordinal);
    }

    public static TheoryData<string> HostileLines() => new()
    {
        "a",
        "key",
        "token=",
        "token_",
        "Bearer ",
        "\"a\\",
        "eyJabcde.",
        "a=",
        "\"token\":",
    };

    [Theory]
    [MemberData(nameof(HostileLines))]
    public void F303_C5_AOneMibHostileLineReturnsInBoundedTime(string unit)
    {
        var sb = new StringBuilder(1024 * 1024 + unit.Length);
        while (sb.Length < 1024 * 1024)
        {
            sb.Append(unit);
        }
        string input = sb.ToString();
        Logging.Redact("warm-up token=x");

        var watch = Stopwatch.StartNew();
        string actual = Logging.Redact(input);
        watch.Stop();

        Assert.True(watch.ElapsedMilliseconds < 1000, $"took {watch.ElapsedMilliseconds} ms");
        Assert.NotEqual("[log line withheld: redaction timed out]", actual);
        Assert.True(Utf8(actual) < 128 * 1024, $"output has {Utf8(actual)} bytes");
    }

    [Fact]
    public void F303_C5_AOneMibLineWithNoSpaceGivesAtMost8192Plus17Bytes()
    {
        string actual = Logging.Redact(new string('a', 1024 * 1024));

        Assert.Equal(new string('a', Cap) + Marker, actual);
        Assert.True(Utf8(actual) <= Cap + 17);
    }

    [Fact]
    public void F303_C5_ANameRunWithACredentialWordAndNoEqualsSignIsLinear()
    {
        string input = string.Concat(Enumerable.Repeat("tokenkey", 100_000)) + " x=1";
        Logging.Redact("warm-up token=x");

        var watch = Stopwatch.StartNew();
        string actual = Logging.Redact(input);
        watch.Stop();

        Assert.True(watch.ElapsedMilliseconds < 1000, $"took {watch.ElapsedMilliseconds} ms");
        Assert.NotEqual("[log line withheld: redaction timed out]", actual);
    }

    [Fact]
    public void F303_EveryRedactionPatternUsesTheNonBacktrackingEngineAndATimeout()
    {
        var regexes = Logging.MatcherSet;

        Assert.NotNull(regexes);
        Assert.Equal(5, regexes!.Length);
        foreach (var re in regexes)
        {
            Assert.True((re.Options & RegexOptions.NonBacktracking) != 0, re.ToString());
            Assert.NotEqual(Regex.InfiniteMatchTimeout, re.MatchTimeout);
        }
    }

    [Fact]
    public void F303_Log_RedactsAChildOutputLine_AndEveryLineOfACrashTrace()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("f303-log-paths");

            Logging.Log($"[serve stdout] Authorization=Bearer {S} SSG_TOKEN={S}");
            Logging.Log($"uncaughtException (terminating=True): boom session_token={S}\n   at X.Y() token={S}\n   at Z() {J}");

            string text = TestEnv.ReadAllTextShared(Logging.LogFilePathForToday());
            Assert.DoesNotContain(S, text, StringComparison.Ordinal);
            Assert.DoesNotContain(J, text, StringComparison.Ordinal);
            Assert.Contains("[serve stdout] Authorization=[redacted] [redacted] SSG_TOKEN=[redacted]", text, StringComparison.Ordinal);
            Assert.Contains("   at X.Y() token=[redacted]", text, StringComparison.Ordinal);
            Assert.Contains("   at Z() [redacted-jwt]", text, StringComparison.Ordinal);
        }
    }

    [Fact]
    public void F303_Log_ACrashTraceLongerThanTheCapKeepsEveryShortLine()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("f303-log-long-trace");
            var trace = new StringBuilder("crash head");
            for (int i = 0; i < 400; i++)
            {
                trace.Append("\n   at Frame").Append(i).Append("() in file.cs:line ").Append(i);
            }

            Logging.Log(trace.ToString());

            string text = TestEnv.ReadAllTextShared(Logging.LogFilePathForToday());
            Assert.Contains("at Frame399()", text, StringComparison.Ordinal);
            Assert.DoesNotContain("[line truncated]", text, StringComparison.Ordinal);
        }
    }

    [Fact]
    public void F303_R3_ATextIsSplitAtNewline_AndATrailingCarriageReturnIsDropped()
    {
        string actual = Logging.Redact($"token={S}\r\nnext line\r\n{{\"api_key\":\"{S}\"}}\n");

        Assert.Equal("token=[redacted]\nnext line\n{\"api_key\":\"[redacted]\"}\n", actual);
        Assert.Equal(actual, Logging.Redact(actual));
    }

    [Fact]
    public void F303_R3_EachLineOfAMessageHasItsOwnCap()
    {
        string actual = Logging.Redact(new string('a', Cap + 10) + "\nshort token=" + S + "\n" + new string('b', Cap));

        Assert.Equal(new string('a', Cap) + Marker + "\nshort token=[redacted]\n" + new string('b', Cap), actual);
    }

    [Fact]
    public void F303_R3_AnOpenQuoteCarriesToTheNextLine_WhichHasNoClosingQuote()
    {
        string actual = Logging.Redact("password=\"ab\nnext token=" + S);

        Assert.Equal("password=[redacted]\n[redacted]", actual);
    }

    private static (string Input, string Expected) V2Hostile(int h)
    {
        switch (h)
        {
            case 1:
            {
                string input = "a=1 " + string.Concat(Enumerable.Repeat("key", 400_000));
                return (input, input.Substring(0, Cap) + Marker);
            }
            case 2:
            {
                string input = "x " + string.Concat(Enumerable.Repeat("a-token-", 200_000)) + ":";
                return (input, input.Substring(0, Cap) + Marker);
            }
            case 3:
                return ("password=a" + string.Concat(Enumerable.Repeat(" b", 500_000)), "password=[redacted]" + Marker);
            default:
                return ("password: a" + string.Concat(Enumerable.Repeat(" b", 500_000)), "password: [redacted]" + Marker);
        }
    }

    [Theory]
    [InlineData(1)]
    [InlineData(2)]
    [InlineData(3)]
    [InlineData(4)]
    public void F303_V2HostileLinesAreBoundedAndLeakNothing(int h)
    {
        var (input, expected) = V2Hostile(h);
        Logging.Redact("warm-up token=x");

        var watch = Stopwatch.StartNew();
        string actual = Logging.Redact(input);
        watch.Stop();

        Assert.True(watch.ElapsedMilliseconds < 2000, $"H{h} took {watch.ElapsedMilliseconds} ms");
        Assert.True(
            actual == expected || actual == "[log line withheld: redaction timed out]",
            $"H{h}: got {actual.Length} chars, starting [{actual.Substring(0, Math.Min(40, actual.Length))}]");
    }

    [Theory]
    [InlineData("KBearer S3CRETabcd1234", "KBearer [redacted]")]
    [InlineData("ſBearer S3CRETabcd1234", "ſBearer [redacted]")]
    [InlineData("toKen=S3CRETabcd1234", "toKen=[redacted]")]
    [InlineData("ſecret=S3CRETabcd1234", "ſecret=[redacted]")]
    [InlineData("Key=S3CRETabcd1234", "Key=[redacted]")]
    [InlineData("xİtoken=S3CRETabcd1234", "xİtoken=[redacted]")]
    public void F303_R3_OnlyTheWordsFold_AndNoClassFoldsANonAsciiLetter(string input, string expected)
    {
        string actual = Logging.Redact(input);

        Assert.Equal(expected, actual);
        Assert.DoesNotContain(S, actual, StringComparison.Ordinal);
        Assert.Equal(actual, Logging.Redact(actual));
    }

    [Fact]
    public void F303_R3_NoPatternUsesTheIgnoreCaseFlag()
    {
        var regexes = Logging.MatcherSet;

        Assert.NotNull(regexes);
        Assert.Equal(5, regexes!.Length);
        foreach (var re in regexes)
        {
            Assert.Equal(RegexOptions.None, re.Options & RegexOptions.IgnoreCase);
        }
    }

    private static async Task<List<string>> PumpAsync(byte[] bytes)
    {
        var lines = new List<string>();
        using var stream = new MemoryStream(bytes);
        await DaemonManager.PumpLinesAsync(stream, lines.Add);
        return lines;
    }

    private const string Repl = "�";

    public static TheoryData<string, byte[], string> InvalidUtf8Vectors() => new()
    {
        { "valid text is kept", Encoding.UTF8.GetBytes("ok K"), "ok K" },
        { "a lone continuation byte", new byte[] { 0x61, 0x80, 0x62 }, "a" + Repl + "b" },
        { "two bad bytes are two parts", new byte[] { 0xFF, 0xFE }, Repl + Repl },
        { "a cut 3-byte sequence is one part", new byte[] { 0x61, 0xE2, 0x82, 0x62 }, "a" + Repl + "b" },
        { "a cut 4-byte sequence is one part", new byte[] { 0x61, 0xF0, 0x9F, 0x98, 0x62 }, "a" + Repl + "b" },
        { "E0 needs A0 to BF", new byte[] { 0xE0, 0x80, 0x80 }, Repl + Repl + Repl },
        { "ED A0 is a surrogate", new byte[] { 0xED, 0xA0, 0x80 }, Repl + Repl + Repl },
        { "F4 90 is above U+10FFFF", new byte[] { 0xF4, 0x90, 0x80, 0x80 }, Repl + Repl + Repl + Repl },
        { "a cut 2-byte sequence at the end", new byte[] { 0x61, 0x62, 0xC3 }, "ab" + Repl },
        {
            "a secret next to bad bytes",
            new byte[] { 0xFF }.Concat(Encoding.ASCII.GetBytes(" token=" + S)).ToArray(),
            Repl + " token=[redacted]"
        },
    };

    [Theory]
    [MemberData(nameof(InvalidUtf8Vectors))]
    public async Task F303_R21_InvalidUtf8_GivesOneReplacementCharacterForEachMaximalPart_ThroughTheChildOutputPath(
        string name, byte[] input, string expected)
    {
        var lines = await PumpAsync(input);

        Assert.True(lines.Count == 1, $"{name}: {lines.Count} lines");
        Assert.True(expected == Logging.Redact(lines[0]), $"{name}: got [{Logging.Redact(lines[0])}]");
    }

    [Fact]
    public async Task F303_R23_TheChildLineFraming_SplitsAtNewline_DropsOneCr_DropsEmptyLines_AndFlushesTheLastLine()
    {
        var lines = await PumpAsync(Encoding.ASCII.GetBytes("a\r\n\r\n\nb\nx\r\r\n\r\npartial"));

        Assert.Equal(new[] { "a", "b", "x\r", "partial" }, lines);
    }

    [Fact]
    public void F303_R22_AMatcherThatCannotBeBuilt_GivesNullMatchers_AndAnError()
    {
        var set = Logging.TryBuildMatchers("(", out string? error);

        Assert.Null(set);
        Assert.False(string.IsNullOrEmpty(error));
        var good = Logging.TryBuildMatchers(null, out string? noError);
        Assert.NotNull(good);
        Assert.Null(noError);
    }

    [Fact]
    public void F303_W1_EveryMatcherBuildsOnTheRunningRuntime()
    {
        var set = Logging.TryBuildMatchers(null, out string? error);

        string runtime = System.Runtime.InteropServices.RuntimeInformation.FrameworkDescription;
        Assert.True(set is not null, $"the matchers do not build on {runtime}: {error}");
        Assert.Equal(5, set!.Length);
        foreach (var re in set)
        {
            Assert.True((re.Options & RegexOptions.NonBacktracking) != 0, re.ToString());
        }

        Assert.True(
            Logging.MatcherSet is not null,
            $"Logging.Matchers is null on {runtime}: {Logging.MatcherInitError}");
        Assert.Null(Logging.MatcherInitError);

        Assert.Equal(
            Logging.NonBacktrackingSizeLimit,
            Convert.ToInt32(AppContext.GetData(Logging.NonBacktrackingSizeKey), System.Globalization.CultureInfo.InvariantCulture));
        Assert.Equal(4000, Logging.NonBacktrackingSizeLimit);
        Assert.Equal("REGEX_NONBACKTRACKING_MAX_AUTOMATA_SIZE", Logging.NonBacktrackingSizeKey);
    }

    [Fact]
    public void F303_W1_EveryCredentialWordIsLowerCaseAsciiLettersUnderscoreOrHyphen()
    {
        foreach (string w in Logging.CredentialWords.Split('|'))
        {
            Assert.Matches("^[a-z_-]+$", w);
        }
    }

    [Fact]
    public void F303_W1_ARealRedactionNeverGivesTheUnavailableText()
    {
        string actual = Logging.Redact($"token={S}");

        Assert.NotEqual("[log line withheld: redaction unavailable]", actual);
        Assert.Equal("token=[redacted]", actual);
    }

    [Fact]
    public void F303_W1_ThePairPatternKeepsAMarginUnderTheSizeLimit()
    {
        string wide = Logging.PairPatternWithTail(20);
        Assert.NotEqual(Logging.PairPatternText, wide);
        Assert.Contains("{0,20}", wide, StringComparison.Ordinal);
        Assert.DoesNotContain("{0,", Logging.PairPatternText, StringComparison.Ordinal);

        var options = RegexOptions.CultureInvariant | RegexOptions.NonBacktracking;
        var ex = Record.Exception(() =>
            new Regex(wide, options, TimeSpan.FromMilliseconds(100)));

        Assert.True(ex is null, ex?.GetType().Name + ": " + ex?.Message);
    }

    private static string WordVariant(string word, int mode) => mode switch
    {
        0 => word,
        1 => word.ToUpperInvariant(),
        2 => string.Concat(word.Select((c, i) => i % 2 == 0 ? char.ToUpperInvariant(c) : c)),
        3 => word.Replace("k", "K"),
        4 => word.Replace("s", "ſ"),
        _ => word.Replace("k", "K").Replace("s", "ſ"),
    };

    [Fact]
    public void F303_W1_TheWordTreeMatchesTheSameStringsAsTheFlatList()
    {
        string[] words = Logging.CredentialWords.Split('|');
        var flat = new Regex(
            @"\A(?:" + Logging.FoldWord(Logging.CredentialWords) + @")\z", RegexOptions.CultureInvariant);
        var tree = new Regex(
            @"\A(?:" + Logging.FoldWordTree(words) + @")\z", RegexOptions.CultureInvariant);

        var inputs = new List<string>();
        foreach (string w in words)
        {
            for (int mode = 0; mode < 6; mode++)
            {
                inputs.Add(WordVariant(w, mode));
            }

            inputs.Add(w.Substring(0, w.Length - 1));
            inputs.Add(w + "x");
            inputs.Add(w.Substring(1));
            inputs.Add(w.Substring(0, w.Length - 1) + "#");
        }

        inputs.AddRange(new[] { "", "a", "access", "access_", "api", "private", "pass", "passw", "au", "aut", "auth", "authorizatio" });

        foreach (string input in inputs)
        {
            Assert.True(flat.IsMatch(input) == tree.IsMatch(input), $"flat and tree differ for [{input}]");
        }

        foreach (string w in words)
        {
            for (int mode = 0; mode < 6; mode++)
            {
                string v = WordVariant(w, mode);
                Assert.True(tree.IsMatch(v), $"the tree does not match the word [{v}]");
            }
        }

        Assert.True(tree.IsMatch("auth") && tree.IsMatch("authorization") && !tree.IsMatch("authori"));
    }

    [Fact]
    public void F303_R22_WithoutMatchers_RedactWithholdsTheLine_AndNeverReturnsTheRawText()
    {
        string actual = Logging.Redact($"token={S}", null);

        Assert.Equal("[log line withheld: redaction unavailable]", actual);
        Assert.DoesNotContain(S, actual, StringComparison.Ordinal);
        Assert.Equal("", Logging.Redact("", null));
        Assert.Equal("", Logging.Redact(null, null));
    }

    [Fact]
    public void F303_R22_WithoutMatchers_LogWritesTheFixedLine_AndTheInitErrorOnce()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("f303-r22-log");
            int logged = 0;

            Logging.LogWith($"first token={S}", null, "ArgumentException: simulated", ref logged);
            Logging.LogWith($"second token={S}", null, "ArgumentException: simulated", ref logged);

            string text = TestEnv.ReadAllTextShared(Logging.LogFilePathForToday());
            Assert.DoesNotContain(S, text, StringComparison.Ordinal);
            Assert.Equal(1, Regex.Matches(text, "redaction init failed: ArgumentException: simulated").Count);
            Assert.Equal(2, Regex.Matches(text, @"\[log line withheld: redaction unavailable\]").Count);
        }
    }

    [Fact]
    public void F303_R22_LogWith_NeverThrows_WhenTheLogCannotBeWritten()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("f303-r22-nothrow");
            Directory.CreateDirectory(Logging.LogFilePathForToday());
            int logged = 0;

            var ex = Record.Exception(() => Logging.LogWith("x", null, "e", ref logged));

            Assert.Null(ex);
        }
    }

    [Theory]
    [InlineData("k", "[kK\\u212A]")]
    [InlineData("S", "[sS\\u017F]")]
    [InlineData("a_b-c|d", "[aA]_[bB]-[cC]|[dD]")]
    public void F303_R3_FoldWordWritesTheClassOfEachLetter(string word, string expected)
    {
        Assert.Equal(expected, Logging.FoldWord(word));
    }

    [Fact]
    public async Task F303_W1_TheServeStderrTailForTheSetupWindowIsRedacted()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("f303-w1-tail");
            var psi = new ProcessStartInfo
            {
                FileName = "cmd.exe",
                Arguments = $"/c echo password={S}& echo session_token={S} 1>&2& echo Authorization=Bearer {S} 1>&2",
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardOutput = true,
                RedirectStandardError = true,
            };
            using var child = Process.Start(psi)!;
            var tail = new List<string>();
            DaemonManager.PipeChildOutput(child, "f303w1", tail);
            Assert.True(child.WaitForExit(4_000));

            var deadline = Stopwatch.StartNew();
            while (deadline.Elapsed < TimeSpan.FromSeconds(4))
            {
                lock (tail)
                {
                    if (tail.Count >= 2)
                    {
                        break;
                    }
                }

                await Task.Delay(25);
            }

            lock (tail)
            {
                Assert.True(tail.Count >= 2, "the stderr tail has two lines");
                Assert.DoesNotContain(tail, line => line.Contains(S, StringComparison.Ordinal));
                Assert.Contains(tail, line => line.StartsWith("session_token=[redacted]", StringComparison.Ordinal));
                Assert.Contains(tail, line => line.StartsWith("Authorization=[redacted] [redacted]", StringComparison.Ordinal));
            }
        }
    }
}
