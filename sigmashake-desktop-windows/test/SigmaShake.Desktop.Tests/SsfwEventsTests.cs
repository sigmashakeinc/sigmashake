#nullable enable

using System;
using System.Linq;
using System.Text;
using System.Text.Json;

using SigmaShake.Desktop.Rpc;

using Ssfw;

using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class SsfwEventsTests
{
    private const string SetupOrigin = "https://app.sigmashake.local";

    private static SsfwEvents Events(Func<int>? livePort = null) =>
        new(SsfwLane.Direct, livePort);

    private static JsonElement Parse(string? json)
    {
        Assert.NotNull(json);
        return JsonDocument.Parse(json!).RootElement.Clone();
    }

    private static int CodePoints(string s) => s.EnumerateRunes().Count();

    [Fact]
    public void Clip_ShortText_IsUnchanged_AndLimitSizedTextIsUnchanged()
    {
        Assert.Equal("abc", SsfwEvents.Clip("abc", 10));
        var exact = new string('a', 4000);
        Assert.Equal(exact, SsfwEvents.Clip(exact, SsfwEvents.MessageLimit));
    }

    [Fact]
    public void Clip_LongText_EndsWithEllipsis_InsideTheLimit()
    {
        var clipped = SsfwEvents.Clip(new string('a', 4001), SsfwEvents.MessageLimit);

        Assert.Equal(4000, CodePoints(clipped));
        Assert.EndsWith("...", clipped, StringComparison.Ordinal);
        Assert.StartsWith(new string('a', 3997), clipped, StringComparison.Ordinal);
    }

    [Fact]
    public void Clip_NeverSplitsASurrogatePair()
    {
        var text = string.Concat(Enumerable.Repeat("\U0001F600", 4001));
        var clipped = SsfwEvents.Clip(text, SsfwEvents.MessageLimit);

        Assert.Equal(4000, CodePoints(clipped));
        Assert.Equal(3997, clipped.EnumerateRunes().Count(r => r.Value == 0x1F600));
        Assert.Equal(clipped, Encoding.UTF8.GetString(Encoding.UTF8.GetBytes(clipped)));
    }

    [Fact]
    public void ToPayload_MapsEveryField()
    {
        var payload = SsfwEvents.ToPayload(new SetupStatus
        {
            Status = "error",
            Stage = "daemon-failed",
            Message = "pay",
            Percent = 42,
            Bytes = 10,
            Total = 20,
        });

        Assert.Equal(SetupStatusPayloadStatus.Error, payload.Status);
        Assert.Equal(SetupStatusPayloadStage.DaemonFailed, payload.Stage);
        Assert.Equal("pay", payload.Message);
        Assert.Equal(42, payload.Percent);
        Assert.Equal(10, payload.Bytes);
        Assert.Equal(20, payload.Total);
    }

    [Fact]
    public void ToPayload_OnlyStatus_LeavesTheRestOut()
    {
        var payload = SsfwEvents.ToPayload(new SetupStatus { Status = "resolving" });

        Assert.Equal(SetupStatusPayloadStatus.Resolving, payload.Status);
        Assert.Null(payload.Stage);
        Assert.Null(payload.Message);
        Assert.Null(payload.Percent);
        Assert.Null(payload.Bytes);
        Assert.Null(payload.Total);
    }

    [Fact]
    public void ToPayload_ClipsALongMessage_SoItIsNotDropped()
    {
        var payload = SsfwEvents.ToPayload(new SetupStatus { Status = "error", Message = new string('x', 9000) });

        Assert.Equal(SsfwEvents.MessageLimit, CodePoints(payload.Message!));
    }

    [Fact]
    public void ToPayload_ClampsNumbers_ToTheContractRange()
    {
        var payload = SsfwEvents.ToPayload(new SetupStatus
        {
            Status = "downloading-ssg",
            Percent = 250,
            Bytes = -5,
            Total = -1,
        });
        Assert.Equal(100, payload.Percent);
        Assert.Equal(0, payload.Bytes);
        Assert.Equal(0, payload.Total);

        Assert.Equal(0, SsfwEvents.ToPayload(new SetupStatus { Status = "downloading-ssg", Percent = -3 }).Percent);
    }

    [Fact]
    public void ToPayload_UnknownStatus_BecomesError_WithTheOriginalInTheMessage()
    {
        var bare = SsfwEvents.ToPayload(new SetupStatus { Status = "weird" });
        Assert.Equal(SetupStatusPayloadStatus.Error, bare.Status);
        Assert.Equal("Unknown startup status 'weird'.", bare.Message);

        var withMessage = SsfwEvents.ToPayload(new SetupStatus { Status = "weird", Message = "more" });
        Assert.Equal("Unknown startup status 'weird'. more", withMessage.Message);
    }

    [Fact]
    public void ToPayload_UnknownStage_IsLeftOut_AndTheStatusStays()
    {
        var payload = SsfwEvents.ToPayload(new SetupStatus { Status = "error", Stage = "no-such-stage" });

        Assert.Equal(SetupStatusPayloadStatus.Error, payload.Status);
        Assert.Null(payload.Stage);
    }

    [Fact]
    public void ToPayload_AnOldLicenseRequiredStage_IsLeftOut()
    {
        Assert.DoesNotContain("LicenseRequired", Enum.GetNames<SetupStatusPayloadStage>());
        var payload = SsfwEvents.ToPayload(new SetupStatus { Status = "error", Stage = "license-required" });

        Assert.Equal(SetupStatusPayloadStatus.Error, payload.Status);
        Assert.Null(payload.Stage);
    }

    [Fact]
    public void SetupStatus_ToTheSetupWindow_IsAV1EventEnvelope()
    {
        var json = Events().SetupStatus(new SetupStatus { Status = "starting-daemon" }, "setup", SetupOrigin);
        var env = Parse(json);

        Assert.Equal(1, env.GetProperty("v").GetInt32());
        Assert.Equal("setupStatus", env.GetProperty("event").GetString());
        Assert.Equal("starting-daemon", env.GetProperty("payload").GetProperty("status").GetString());
        Assert.False(env.TryGetProperty("id", out _));
    }

    [Fact]
    public void SetupStatus_WithALongMessage_StillSends_WithTheClippedMessage()
    {
        var json = Events().SetupStatus(
            new SetupStatus { Status = "error", Stage = "daemon-failed", Message = new string('m', 5000) },
            "setup",
            SetupOrigin);

        var message = Parse(json).GetProperty("payload").GetProperty("message").GetString()!;
        Assert.Equal(SsfwEvents.MessageLimit, CodePoints(message));
    }

    [Fact]
    public void Emit_ForeignOrigin_UnknownWindow_AndEmptyOrigin_AreNotSent()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ssfwev-refuse");
            var events = Events();
            var status = new SetupStatus { Status = "ready" };

            Assert.Null(events.SetupStatus(status, "setup", "https://evil.example"));
            Assert.Null(events.SetupStatus(status, "setup", ""));
            Assert.Null(events.SetupStatus(status, "nowhere", SetupOrigin));
        }
    }

    [Fact]
    public void Emit_InvalidPayload_IsDropped_NotThrown()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ssfwev-invalid");

            var bad = new SetupStatusPayload(SetupStatusPayloadStatus.Ready, Percent: 150);
            Assert.Null(Events().Emit(SsfwEvent.SetupStatus, bad, "setup", SetupOrigin));
        }
    }

    [Fact]
    public void Emit_EventToTheMainWindow_NeedsNoLicense_OnlyTheLivePort()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ssfwev-license");
            var payload = new SessionAttentionPayload("b", "i", "/r", "t");

            Assert.NotNull(Events(() => 5599).Emit(SsfwEvent.SessionAttention, payload, "main", "http://127.0.0.1:5599"));
            Assert.Null(Events(() => 0).Emit(SsfwEvent.SessionAttention, payload, "main", "http://127.0.0.1:5599"));
        }
    }

    [Fact]
    public void TheSetupAndWizardWindows_ReceiveOnlySetupStatus_AndNavigate()
    {
        foreach (var window in new[] { "setup", "wizard" })
        {
            foreach (var evt in Enum.GetValues<SsfwEvent>())
            {
                var decision = SsfwAcl.EventAllowed(window, SetupOrigin, SsfwOs.Win, SsfwLane.Direct, evt);
                var expected = (window == "setup" && evt == SsfwEvent.SetupStatus) || evt == SsfwEvent.Navigate;
                Assert.True(decision.Allow == expected, $"{window} / {SsfwWire.Name(evt)}: {decision.Reason}");
            }
        }
    }

    [Fact]
    public void DefaultCtor_BuildsAnEmitter_ForTheCurrentLane()
    {
        var json = new SsfwEvents().SetupStatus(new SetupStatus { Status = "ready" }, "setup", SetupOrigin);

        Assert.Equal("setupStatus", Parse(json).GetProperty("event").GetString());
    }
}
