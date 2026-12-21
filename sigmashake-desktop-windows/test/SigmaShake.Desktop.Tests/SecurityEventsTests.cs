using System;
using System.Collections.Generic;
using System.Linq;
using System.Text.Json;
using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class SecurityEventsTests
{
    private static JsonElement Payload(string line)
    {
        Assert.StartsWith("SECEVENT ", line);
        return JsonDocument.Parse(line.Substring("SECEVENT ".Length)).RootElement.Clone();
    }

    [Fact]
    public void Format_HasEventSeverityAndFields_OnOneLine()
    {
        string line = SecurityEvents.Format("rpc_origin_rejected", "warn",
            new Dictionary<string, string> { ["origin"] = "https://evil.example", ["channel"] = "setup" });

        Assert.DoesNotContain('\n', line);
        var p = Payload(line);
        Assert.Equal("rpc_origin_rejected", p.GetProperty("event").GetString());
        Assert.Equal("warn", p.GetProperty("severity").GetString());
        Assert.Equal("https://evil.example", p.GetProperty("fields").GetProperty("origin").GetString());
        Assert.Equal("setup", p.GetProperty("fields").GetProperty("channel").GetString());
    }

    [Theory]
    [InlineData("")]
    [InlineData("Bad_Name")]
    [InlineData("1abc")]
    [InlineData("has space")]
    [InlineData("a-b")]
    public void Format_InvalidEventName_BecomesInvalidEventName(string name)
    {
        Assert.Equal("invalid_event_name", Payload(SecurityEvents.Format(name, "info", null)).GetProperty("event").GetString());
    }

    [Fact]
    public void Format_NameOf64Chars_Passes_And65Fails()
    {
        string ok = "a" + new string('b', 63);
        Assert.Equal(ok, Payload(SecurityEvents.Format(ok, "info", null)).GetProperty("event").GetString());
        Assert.Equal("invalid_event_name", Payload(SecurityEvents.Format(ok + "b", "info", null)).GetProperty("event").GetString());
    }

    [Theory]
    [InlineData("info", "info")]
    [InlineData("warn", "warn")]
    [InlineData("high", "high")]
    [InlineData("critical", "warn")]
    [InlineData("", "warn")]
    public void Format_Severity_IsOneOfThree_ElseWarn(string given, string expected)
    {
        Assert.Equal(expected, Payload(SecurityEvents.Format("x_event", given, null)).GetProperty("severity").GetString());
    }

    [Fact]
    public void Format_NullFields_GiveAnEmptyFieldsObject()
    {
        var p = Payload(SecurityEvents.Format("x_event", "info", null));
        Assert.Empty(p.GetProperty("fields").EnumerateObject());
    }

    [Fact]
    public void Format_NeverCarriesATokenOrABearerOrAJwt()
    {
        const string jwt = "eyJ" + "fakeHeaderExample.eyJ" + "fakePayloadExample.fakeSignatureExample";
        string line = SecurityEvents.Format("x_event", "high", new Dictionary<string, string>
        {
            ["url"] = "https://127.0.0.1:5599/?token=SECRETVALUE123",
            ["header"] = "Authorization: Bearer SECRETVALUE456",
            ["jwt"] = "x " + jwt,
            ["password"] = "hunter2hunter2",
        });

        Assert.DoesNotContain("SECRETVALUE123", line);
        Assert.DoesNotContain("SECRETVALUE456", line);
        Assert.DoesNotContain(jwt, line);
        Assert.DoesNotContain("hunter2hunter2", line);
        Assert.Contains("[redacted]", line);
    }

    [Fact]
    public void Format_CutsAValueTo300Chars()
    {
        var p = Payload(SecurityEvents.Format("x_event", "info",
            new Dictionary<string, string> { ["long"] = new string('a', 1000) }));
        Assert.Equal(300, p.GetProperty("fields").GetProperty("long").GetString()!.Length);
    }

    [Fact]
    public void Scrub_NeverCutsInsideASurrogatePair()
    {
        string s = new string('a', 299) + "\U0001F600" + "tail";
        string r = SecurityEvents.Scrub(s);
        Assert.Equal(299, r.Length);
        Assert.False(char.IsHighSurrogate(r[^1]));
    }

    [Fact]
    public void Format_EscapesANewLineInAValue_SoOneEventIsOneLine()
    {
        string line = SecurityEvents.Format("x_event", "info",
            new Dictionary<string, string> { ["why"] = "line one\nline two\r\nline three" });
        Assert.DoesNotContain('\n', line);
        Assert.DoesNotContain('\r', line);
        Assert.Contains("line one", Payload(line).GetProperty("fields").GetProperty("why").GetString());
    }

    [Fact]
    public void Format_SortsTheFieldKeys()
    {
        string line = SecurityEvents.Format("x_event", "info",
            new Dictionary<string, string> { ["b"] = "2", ["a"] = "1", ["c"] = "3" });
        var keys = Payload(line).GetProperty("fields").EnumerateObject().Select(o => o.Name).ToArray();
        Assert.Equal(new[] { "a", "b", "c" }, keys);
    }

    [Fact]
    public void RefusesAdopt_WritesAServeOwnershipRefusedEvent_WithPortAndReason()
    {
        var saved = SigmaShake.Desktop.Daemon.ServeProof.AdoptRefusalOf;
        try
        {
            using (TestEnv.EnterGate())
            {
                using var home = new TempHomeScope("secevent-adopt");
                SigmaShake.Desktop.Daemon.ServeProof.AdoptRefusalOf = (_, _, _) => "not our ssg serve";

                Assert.True(SigmaShake.Desktop.Daemon.DaemonManager.RefusesAdopt(5601, 4242, null));

                string text = TestEnv.ReadAllTextShared(Logging.LogFilePathForToday());
                var line = Assert.Single(text.Split('\n'),
                    l => l.Contains("SECEVENT ") && l.Contains("\"serve_ownership_refused\""));
                Assert.Contains("\"severity\":\"high\"", line);
                Assert.Contains("\"port\":\"5601\"", line);
                Assert.Contains("\"reason\":\"not our ssg serve\"", line);
            }
        }
        finally
        {
            SigmaShake.Desktop.Daemon.ServeProof.AdoptRefusalOf = saved;
        }
    }

    [Fact]
    public void Log_AppendsOneRecordToTheDesktopLog_AndNeverThrows()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("secevent-log");

            SecurityEvents.Log("update_verify_failed", "high", ("reason", "sha256_mismatch"));
            SecurityEvents.Log("Bad Name", "nope");

            string text = TestEnv.ReadAllTextShared(Logging.LogFilePathForToday());
            var lines = text.Split('\n', StringSplitOptions.RemoveEmptyEntries)
                .Where(l => l.Contains("SECEVENT ")).ToList();
            var mine = Assert.Single(lines, l => l.Contains("\"update_verify_failed\""));
            var first = Payload(mine.Substring(mine.IndexOf("SECEVENT ", StringComparison.Ordinal)));
            Assert.Equal("update_verify_failed", first.GetProperty("event").GetString());
            Assert.Equal("high", first.GetProperty("severity").GetString());
            Assert.Equal("sha256_mismatch", first.GetProperty("fields").GetProperty("reason").GetString());
            Assert.Contains(lines, l => l.Contains("\"invalid_event_name\""));
        }
    }
}
