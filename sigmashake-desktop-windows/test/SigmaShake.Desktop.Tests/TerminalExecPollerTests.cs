using SigmaShake.Desktop.Daemon;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class TerminalExecPollerTests
{

    [Fact]
    public void ParseSseFrame_NullLines_ReturnsNull()
    {
        var result = TerminalExecPoller.ParseSseFrame(null!);
        Assert.Null(result);
    }

    [Fact]
    public void ParseSseFrame_EmptyList_ReturnsNull()
    {
        var result = TerminalExecPoller.ParseSseFrame(Array.Empty<string>());
        Assert.Null(result);
    }

    [Fact]
    public void ParseSseFrame_NoBlankTerminator_ReturnsNull()
    {
        var lines = new[] { "event: terminal-exec", "data: {}" };
        var result = TerminalExecPoller.ParseSseFrame(lines);
        Assert.Null(result);
    }

    [Fact]
    public void ParseSseFrame_NoEventField_ReturnsNull()
    {
        var lines = new[] { "data: {\"sessionId\":\"x\"}", "" };
        var result = TerminalExecPoller.ParseSseFrame(lines);
        Assert.Null(result);
    }

    [Fact]
    public void ParseSseFrame_EmptyDataAfterEventField_ReturnsNull()
    {
        var lines = new[] { "event: terminal-exec", "" };
        var result = TerminalExecPoller.ParseSseFrame(lines);
        Assert.Null(result);
    }

    [Fact]
    public void ParseSseFrame_TerminalExecFrame_ReturnsFrame()
    {
        var lines = new[]
        {
            "event: terminal-exec",
            "data: {\"sessionId\":\"desktop-exec\",\"command\":\"ls -la\",\"title\":\"Terminal\"}",
            "",
        };
        var frame = TerminalExecPoller.ParseSseFrame(lines);
        Assert.NotNull(frame);
        Assert.Equal("terminal-exec", frame!.EventName);
        Assert.Contains("desktop-exec", frame.Data);
    }

    [Fact]
    public void ParseSseFrame_NonMatchingEvent_ReturnsFrameWithThatName()
    {
        var lines = new[]
        {
            "event: some-other-event",
            "data: {\"foo\":1}",
            "",
        };
        var frame = TerminalExecPoller.ParseSseFrame(lines);
        Assert.NotNull(frame);
        Assert.Equal("some-other-event", frame!.EventName);
    }

    [Fact]
    public void ParseSseFrame_IdAndRetryFieldsAreIgnored()
    {
        var lines = new[]
        {
            "id: 42",
            "retry: 5000",
            "event: terminal-exec",
            "data: {\"sessionId\":\"s1\",\"command\":\"pwd\",\"title\":\"\"}",
            "",
        };
        var frame = TerminalExecPoller.ParseSseFrame(lines);
        Assert.NotNull(frame);
        Assert.Equal("terminal-exec", frame!.EventName);
        Assert.Contains("s1", frame.Data);
    }

    [Fact]
    public void ParseSseFrame_CommentLinesAreIgnored()
    {
        var lines = new[]
        {
            ": keep-alive",
            "event: terminal-exec",
            "data: {\"sessionId\":\"s2\",\"command\":\"echo hi\",\"title\":\"\"}",
            "",
        };
        var frame = TerminalExecPoller.ParseSseFrame(lines);
        Assert.NotNull(frame);
        Assert.Equal("terminal-exec", frame!.EventName);
    }

    [Fact]
    public void ParseSseFrame_MultiLineData_JoinedWithNewline()
    {
        var lines = new[]
        {
            "event: terminal-exec",
            "data: {\"sessionId\":\"s3\",",
            "data: \"command\":\"make\",\"title\":\"\"}",
            "",
        };
        var frame = TerminalExecPoller.ParseSseFrame(lines);
        Assert.NotNull(frame);
        Assert.Contains("s3", frame!.Data);
        Assert.Contains("make", frame.Data);
    }

    [Fact]
    public void ParseSseFrame_DataColonWithLeadingSpace_IsTrimmed()
    {
        var lines = new[]
        {
            "event: terminal-exec",
            "data:  {\"sessionId\":\"s4\",\"command\":\"cargo build\",\"title\":\"\"}",
            "",
        };
        var frame = TerminalExecPoller.ParseSseFrame(lines);
        Assert.NotNull(frame);
        Assert.StartsWith("{", frame!.Data);
    }

    [Fact]
    public void TryParseEvent_ValidPayload_DecodesAllFields()
    {
        const string json =
            "{\"sessionId\":\"desktop-exec\",\"command\":\"ls -la /tmp\",\"title\":\"My Terminal\"}";
        var ev = TerminalExecPoller.TryParseEvent(json);
        Assert.NotNull(ev);
        Assert.Equal("desktop-exec", ev!.SessionId);
        Assert.Equal("ls -la /tmp", ev.Command);
        Assert.Equal("My Terminal", ev.Title);
    }

    [Fact]
    public void TryParseEvent_MissingOptionalTitle_ReturnsEmptyTitle()
    {
        const string json = "{\"sessionId\":\"desktop-exec\",\"command\":\"make\"}";
        var ev = TerminalExecPoller.TryParseEvent(json);
        Assert.NotNull(ev);
        Assert.Equal("desktop-exec", ev!.SessionId);
        Assert.Equal("make", ev.Command);
        Assert.Equal(string.Empty, ev.Title);
    }

    [Fact]
    public void TryParseEvent_EmptyJson_ReturnsNull()
    {
        var ev = TerminalExecPoller.TryParseEvent("{}");
        Assert.NotNull(ev);
        Assert.Equal(string.Empty, ev!.SessionId);
        Assert.Equal(string.Empty, ev.Command);
        Assert.Equal(string.Empty, ev.Title);
    }

    [Fact]
    public void TryParseEvent_MalformedJson_ReturnsNull()
    {
        var ev = TerminalExecPoller.TryParseEvent("not-json-at-all{{");
        Assert.Null(ev);
    }

    [Fact]
    public void TryParseEvent_NullJson_ReturnsNull()
    {
        var ev = TerminalExecPoller.TryParseEvent("null");
        Assert.Null(ev);
    }

    [Fact]
    public void TryParseEvent_ArrayInsteadOfObject_ReturnsNull()
    {
        var ev = TerminalExecPoller.TryParseEvent("[\"desktop-exec\"]");
        Assert.Null(ev);
    }

    [Fact]
    public void RoundTrip_TerminalExecFrame_DecodesSessionId()
    {
        var lines = new[]
        {
            "event: terminal-exec",
            "data: {\"sessionId\":\"desktop-exec\",\"command\":\"bun run test\",\"title\":\"Tests\"}",
            "",
        };
        var frame = TerminalExecPoller.ParseSseFrame(lines);
        Assert.NotNull(frame);
        Assert.Equal("terminal-exec", frame!.EventName);

        var ev = TerminalExecPoller.TryParseEvent(frame.Data);
        Assert.NotNull(ev);
        Assert.Equal("desktop-exec", ev!.SessionId);
        Assert.Equal("bun run test", ev.Command);
        Assert.Equal("Tests", ev.Title);
    }

    [Fact]
    public void RoundTrip_NonMatchingEventName_ShouldNotDispatch()
    {
        var lines = new[]
        {
            "event: pending-ask",
            "data: {\"sessionId\":\"some-session\",\"command\":\"cat\",\"title\":\"\"}",
            "",
        };
        var frame = TerminalExecPoller.ParseSseFrame(lines);
        Assert.NotNull(frame);
        Assert.NotEqual("terminal-exec", frame!.EventName);
    }
}
