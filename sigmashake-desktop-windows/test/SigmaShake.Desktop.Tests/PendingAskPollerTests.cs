using System.Linq;
using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Ui;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class PendingAskPollerTests
{

    private static PendingRow Row(string id, string? tool = null, string? target = null,
        string? prompt = null, string? ruleMessage = null) =>
        new(id, tool, target, prompt, ruleMessage);

    private static PendingFetchResult OkResult(params PendingRow[] rows) =>
        new(Ok: true, IsUnauthorized: false, Rows: rows);

    private static PendingFetchResult UnauthorizedResult() =>
        new(Ok: false, IsUnauthorized: true, Rows: Array.Empty<PendingRow>());

    private static PendingFetchResult FailResult() =>
        new(Ok: false, IsUnauthorized: false, Rows: Array.Empty<PendingRow>());

    [Fact]
    public void ParsePendingRows_EmptyArray_ReturnsEmpty()
    {
        var rows = PendingAskPoller.ParsePendingRows("[]");
        Assert.Empty(rows);
    }

    [Fact]
    public void ParsePendingRows_SingleRow_RealWireShape_ParsesAllFields()
    {
        const string json = """
            [
              {
                "id":          "approval-abc-123",
                "ruleId":      "rule-42",
                "ruleMessage": "Bash commands require approval",
                "prompt":      "run tests?",
                "toolCall": {
                  "tool": "Bash",
                  "input": {
                    "command": "npm test",
                    "restart": false
                  }
                }
              }
            ]
            """;

        var rows = PendingAskPoller.ParsePendingRows(json);
        Assert.Single(rows);
        var row = rows[0];
        Assert.Equal("approval-abc-123", row.Id);
        Assert.Equal("Bash", row.Tool);
        Assert.Equal("npm test", row.Target);
        Assert.Equal("run tests?", row.Prompt);
        Assert.Equal("Bash commands require approval", row.RuleMessage);
    }

    [Fact]
    public void ParsePendingRows_SkipsRowsMissingId()
    {
        const string json = """
            [
              { "toolCall": { "tool": "Edit", "input": {} } },
              { "id": "",  "toolCall": { "tool": "Read", "input": {} } },
              { "id": "valid-id", "ruleMessage": "msg",
                "toolCall": { "tool": "Write", "input": { "file_path": "/a/b.ts" } } }
            ]
            """;

        var rows = PendingAskPoller.ParsePendingRows(json);
        Assert.Single(rows);
        Assert.Equal("valid-id", rows[0].Id);
    }

    [Fact]
    public void ParsePendingRows_MultipleRows_AllParsed()
    {
        const string json = """
            [
              { "id": "id1", "toolCall": { "tool": "Bash",  "input": { "command": "ls" } } },
              { "id": "id2", "toolCall": { "tool": "Edit",  "input": { "file_path": "/a/foo.ts" } } },
              { "id": "id3", "toolCall": { "tool": "Write", "input": { "file_path": "/b/bar.ts" } } }
            ]
            """;

        var rows = PendingAskPoller.ParsePendingRows(json);
        Assert.Equal(3, rows.Count);
        Assert.Equal("id1", rows[0].Id);
        Assert.Equal("id2", rows[1].Id);
        Assert.Equal("id3", rows[2].Id);
    }

    [Fact]
    public void ParsePendingRows_MalformedJson_ReturnsEmpty()
    {
        var rows = PendingAskPoller.ParsePendingRows("NOT JSON AT ALL {{{");
        Assert.Empty(rows);
    }

    [Fact]
    public void ParsePendingRows_JsonObject_NotArray_ReturnsEmpty()
    {
        var rows = PendingAskPoller.ParsePendingRows("""{"id":"x"}""");
        Assert.Empty(rows);
    }

    [Fact]
    public void ParsePendingRows_ArrayWithNonObjectElement_SkipsThatElement()
    {
        const string json = """
            [
              42,
              null,
              { "id": "real-id", "toolCall": { "tool": "Bash", "input": { "command": "echo hi" } } }
            ]
            """;

        var rows = PendingAskPoller.ParsePendingRows(json);
        Assert.Single(rows);
        Assert.Equal("real-id", rows[0].Id);
    }

    [Fact]
    public void ParsePendingRows_Target_FilePath_UsesBasename()
    {
        const string json = """
            [{ "id": "x", "toolCall": { "tool": "Edit",
               "input": { "file_path": "/home/user/myproject/src/foo.ts",
                          "command": "ignored", "cwd": "also-ignored" } } }]
            """;

        var rows = PendingAskPoller.ParsePendingRows(json);
        Assert.Equal("foo.ts", rows[0].Target);
    }

    [Fact]
    public void ParsePendingRows_Target_Command_WhenNoFilePath()
    {
        const string json = """
            [{ "id": "x", "toolCall": { "tool": "Bash",
               "input": { "command": "npm run build", "cwd": "ignored" } } }]
            """;

        var rows = PendingAskPoller.ParsePendingRows(json);
        Assert.Equal("npm run build", rows[0].Target);
    }

    [Fact]
    public void ParsePendingRows_Target_Command_TruncatedAt60Chars()
    {
        var longCmd = new string('x', 80);
        var json = $$"""[{ "id": "x", "toolCall": { "tool": "Bash", "input": { "command": "{{longCmd}}" } } }]""";

        var rows = PendingAskPoller.ParsePendingRows(json);
        Assert.Equal(60, rows[0].Target!.Length);
        Assert.Equal(longCmd[..60], rows[0].Target);
    }

    [Fact]
    public void ParsePendingRows_Target_Cwd_BasenameWhenNoFilePathOrCommand()
    {
        const string json = """
            [{ "id": "x", "toolCall": { "tool": "Bash",
               "input": { "cwd": "/home/user/someproject" } } }]
            """;

        var rows = PendingAskPoller.ParsePendingRows(json);
        Assert.Equal("someproject", rows[0].Target);
    }

    [Fact]
    public void ParsePendingRows_Target_RuleMessage_WhenNoInput()
    {
        const string json = """
            [{ "id": "x", "ruleMessage": "No write to prod",
               "toolCall": { "tool": "Write", "input": {} } }]
            """;

        var rows = PendingAskPoller.ParsePendingRows(json);
        Assert.Equal("No write to prod", rows[0].Target);
    }

    [Fact]
    public void ParsePendingRows_Target_ToolName_WhenNoInputNorRuleMessage()
    {
        const string json = """
            [{ "id": "x", "toolCall": { "tool": "Read", "input": {} } }]
            """;

        var rows = PendingAskPoller.ParsePendingRows(json);
        Assert.Equal("Read", rows[0].Target);
    }

    [Fact]
    public void ParsePendingRows_Target_WindowsPath_UsesBasename()
    {
        const string json = """
            [{ "id": "x", "toolCall": { "tool": "Edit",
               "input": { "file_path": "C:\\Users\\user\\project\\main.cs" } } }]
            """;

        var rows = PendingAskPoller.ParsePendingRows(json);
        Assert.Equal("main.cs", rows[0].Target);
    }

    [Fact]
    public void ParsePendingRows_NoToolCall_ReturnsRowWithNulls()
    {
        const string json = """[{ "id": "x", "ruleMessage": "something", "prompt": "ok?" }]""";

        var rows = PendingAskPoller.ParsePendingRows(json);
        Assert.Single(rows);
        Assert.Equal("x", rows[0].Id);
        Assert.Null(rows[0].Tool);
        Assert.Equal("something", rows[0].Target);
    }

    [Fact]
    public void Dedup_FirstTick_FiresBalloonForEachNewApproval()
    {
        var tracker = new PendingDedupeTracker();

        var notes = tracker.Tick(2, OkResult(
            Row("id1", "Bash", "npm test"),
            Row("id2", "Edit", "foo.ts")));

        Assert.Equal(2, notes.Count);
        Assert.All(notes, n => Assert.Equal("open", n.ClickAction));
    }

    [Fact]
    public void Dedup_SameApprovalOnSecondTick_DoesNotRefire()
    {
        var tracker = new PendingDedupeTracker();

        tracker.Tick(1, OkResult(Row("id1", "Bash", "ls")));
        var notes = tracker.Tick(1, OkResult(Row("id1", "Bash", "ls")));

        Assert.Empty(notes);
    }

    [Fact]
    public void Dedup_ApprovalClearsAndReturns_ReFires()
    {
        var tracker = new PendingDedupeTracker();

        var first = tracker.Tick(1, OkResult(Row("id1", "Bash", "ls")));
        Assert.Single(first);

        tracker.Tick(0, null);

        var third = tracker.Tick(1, OkResult(Row("id1", "Bash", "ls")));
        Assert.Single(third);
    }

    [Fact]
    public void Dedup_NewApprovalAddedLater_FiresForNewOnly()
    {
        var tracker = new PendingDedupeTracker();

        tracker.Tick(1, OkResult(Row("id1", "Bash", "ls")));

        var notes = tracker.Tick(2, OkResult(
            Row("id1", "Bash", "ls"),
            Row("id2", "Edit", "foo.ts")));

        Assert.Single(notes);
        Assert.Contains("Edit", notes[0].Body);
    }

    [Fact]
    public void Dedup_Unauthorized_FallsBackToCountOnlyBalloon()
    {
        var tracker = new PendingDedupeTracker();

        var notes = tracker.Tick(3, UnauthorizedResult());

        Assert.Single(notes);
        Assert.Contains("3", notes[0].Body);
        Assert.Equal("open", notes[0].ClickAction);
    }

    [Fact]
    public void Dedup_Unauthorized_SameCount_DoesNotRefireCountBalloon()
    {
        var tracker = new PendingDedupeTracker();

        tracker.Tick(2, UnauthorizedResult());
        var notes = tracker.Tick(2, UnauthorizedResult());

        Assert.Empty(notes);
    }

    [Fact]
    public void Dedup_Unauthorized_CountChanges_ReFires()
    {
        var tracker = new PendingDedupeTracker();

        var first = tracker.Tick(2, UnauthorizedResult());
        Assert.Single(first);

        var second = tracker.Tick(3, UnauthorizedResult());
        Assert.Single(second);
        Assert.Contains("3", second[0].Body);
    }

    [Fact]
    public void Dedup_FetchFailed_FallsBackToCountOnly()
    {
        var tracker = new PendingDedupeTracker();

        var notes = tracker.Tick(1, FailResult());

        Assert.Single(notes);
        Assert.Contains("1", notes[0].Body);
    }

    [Fact]
    public void Dedup_NullFetch_FallsBackToCountOnly()
    {
        var tracker = new PendingDedupeTracker();

        var notes = tracker.Tick(2, null);

        Assert.Single(notes);
        Assert.Contains("2", notes[0].Body);
    }

    [Fact]
    public void Dedup_ZeroParsedRows_PendingPositive_FallsBackToCountOnly()
    {
        var tracker = new PendingDedupeTracker();

        var emptyOkResult = new PendingFetchResult(
            Ok: true, IsUnauthorized: false, Rows: Array.Empty<PendingRow>());
        var notes = tracker.Tick(2, emptyOkResult);

        Assert.Single(notes);
        Assert.Contains("2", notes[0].Body);
        Assert.Equal("open", notes[0].ClickAction);
    }

    [Fact]
    public void Dedup_ZeroParsedRows_SameCount_DoesNotRefireCountBalloon()
    {
        var tracker = new PendingDedupeTracker();

        var emptyOkResult = new PendingFetchResult(
            Ok: true, IsUnauthorized: false, Rows: Array.Empty<PendingRow>());

        tracker.Tick(2, emptyOkResult);
        var notes = tracker.Tick(2, emptyOkResult);

        Assert.Empty(notes);
    }

    [Fact]
    public void Dedup_ZeroParsedRows_CountChanges_ReFires()
    {
        var tracker = new PendingDedupeTracker();

        var emptyOkResult = new PendingFetchResult(
            Ok: true, IsUnauthorized: false, Rows: Array.Empty<PendingRow>());

        tracker.Tick(1, emptyOkResult);
        var notes = tracker.Tick(2, emptyOkResult);

        Assert.Single(notes);
        Assert.Contains("2", notes[0].Body);
    }

    [Fact]
    public void Dedup_ZeroPending_SetClearedAndNoBalloon()
    {
        var tracker = new PendingDedupeTracker();

        var notes = tracker.Tick(0, null);

        Assert.Empty(notes);
    }

    [Fact]
    public void Dedup_ClickActionIsAlwaysOpen_PerApprovalPath()
    {
        var tracker = new PendingDedupeTracker();

        var notes = tracker.Tick(1, OkResult(Row("id1", "Bash", "ls")));

        Assert.Single(notes);
        Assert.Equal("open", notes[0].ClickAction);
    }

    [Fact]
    public void Dedup_BalloonTitle_PerApproval_IsSessionNeedsApproval()
    {
        var tracker = new PendingDedupeTracker();

        var notes = tracker.Tick(1, OkResult(Row("id1", "Edit", "foo.ts")));

        Assert.Single(notes);
        Assert.Equal("Session needs your approval", notes[0].Title);
    }

    [Fact]
    public void Dedup_BalloonBody_PerApproval_IsToolDashTarget()
    {
        var tracker = new PendingDedupeTracker();

        var notes = tracker.Tick(1, OkResult(Row("id1", "Bash", "npm test")));

        Assert.Single(notes);
        Assert.Equal("Bash - npm test", notes[0].Body);
    }

    [Fact]
    public void Dedup_BalloonTitle_CountOnly_IsSigmaShake()
    {
        var tracker = new PendingDedupeTracker();

        var notes = tracker.Tick(2, UnauthorizedResult());

        Assert.Single(notes);
        Assert.Equal("SigmaShake", notes[0].Title);
    }

    [Fact]
    public void Dedup_CountOnlySingular_SaysSession()
    {
        var tracker = new PendingDedupeTracker();

        var notes = tracker.Tick(1, UnauthorizedResult());

        Assert.Single(notes);
        Assert.Contains("1 agent session", notes[0].Body);
        Assert.DoesNotContain("sessions", notes[0].Body);
    }

    [Fact]
    public void Dedup_CountOnlyPlural_SaysSessions()
    {
        var tracker = new PendingDedupeTracker();

        var notes = tracker.Tick(4, UnauthorizedResult());

        Assert.Single(notes);
        Assert.Contains("4 agent sessions", notes[0].Body);
    }

    [Fact]
    public void Menus_PendingApproval_IsInKnownActions()
    {
        Assert.Contains("pending-approval", Menus.KnownActions);
    }

    [Fact]
    public void Menus_BuildTrayMenu_PendingZero_NoPendingRow()
    {
        var state = new TrayMenuState("1.0.0", null, null, PendingCount: 0);

        var items = Menus.BuildTrayMenu(state);
        var buttons = items.OfType<TrayButton>().ToList();
        Assert.DoesNotContain(buttons, b => b.Action == "pending-approval");
    }

    [Fact]
    public void Menus_BuildTrayMenu_PendingOne_ShowsSingularLabel()
    {
        var state = new TrayMenuState("1.0.0", null, null, PendingCount: 1);

        var items = Menus.BuildTrayMenu(state);
        var pending = items.OfType<TrayButton>().First(b => b.Action == "pending-approval");
        Assert.Contains("1 pending approval -", pending.Label);
        Assert.DoesNotContain("approvals", pending.Label);
    }

    [Fact]
    public void Menus_BuildTrayMenu_PendingMany_ShowsPluralLabel()
    {
        var state = new TrayMenuState("1.0.0", null, null, PendingCount: 5);

        var items = Menus.BuildTrayMenu(state);
        var pending = items.OfType<TrayButton>().First(b => b.Action == "pending-approval");
        Assert.Contains("5 pending approvals -", pending.Label);
    }

    [Fact]
    public void Menus_BuildTrayMenu_PendingRow_LabelIsAsciiOnly()
    {
        var state = new TrayMenuState("1.0.0", null, null, PendingCount: 3);

        var items = Menus.BuildTrayMenu(state);
        var pending = items.OfType<TrayButton>().First(b => b.Action == "pending-approval");
        Assert.All(pending.Label, ch => Assert.True(ch <= 127,
            $"Non-ASCII U+{(int)ch:X4} in label: \"{pending.Label}\""));
    }

    [Fact]
    public void TrayMenuState_DefaultPendingCount_IsZero()
    {
        var state = new TrayMenuState("1.0.0", null, null);
        Assert.Equal(0, state.PendingCount);
    }
}
