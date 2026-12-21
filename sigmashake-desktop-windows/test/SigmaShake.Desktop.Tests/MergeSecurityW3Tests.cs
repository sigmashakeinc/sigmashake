using SigmaShake.Desktop.Rpc;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class MergeSecurityW3Tests
{
    internal static string MethodBody(string source, string signature)
    {
        var start = source.IndexOf(signature, StringComparison.Ordinal);
        Assert.True(start >= 0, "signature not found: " + signature);
        var end = source.IndexOf("\n    }", start, StringComparison.Ordinal);
        Assert.True(end > start, "end of method not found: " + signature);
        return source.Substring(start, end - start);
    }

    internal static int Count(string text, string needle)
    {
        var count = 0;
        for (var at = text.IndexOf(needle, StringComparison.Ordinal);
             at >= 0;
             at = text.IndexOf(needle, at + needle.Length, StringComparison.Ordinal))
        {
            count++;
        }

        return count;
    }

    [Fact]
    public void ViewBridge_ForeignOriginText_IsNeverRead()
    {
        var body = MethodBody(RpcAdmissionTests.ReadApp("Ui", "ViewBridge.cs"), "private async void OnWebMessageReceived(");

        const string gate = "if (IsAllowedMessageOrigin(e.Source))";
        const string read = "e.TryGetWebMessageAsString()";
        var gateAt = body.IndexOf(gate, StringComparison.Ordinal);
        var readAt = body.IndexOf(read, StringComparison.Ordinal);

        Assert.True(gateAt >= 0, "the origin gate is missing before the read");
        Assert.Equal(1, Count(body, read));
        Assert.True(gateAt < readAt, "the read runs before the origin gate");
        Assert.DoesNotContain("}", body.Substring(gateAt, readAt - gateAt));
        Assert.DoesNotMatch(@"(?<!Post)WebMessageAsJson", body);
    }

    [Fact]
    public void DesktopWindow_ForeignOriginDashboardMessage_IsNeverRead()
    {
        var body = MethodBody(RpcAdmissionTests.ReadApp("Ui", "DesktopWindow.cs"), "private async void OnGlassWebMessageReceived(");

        const string gate = "if (!DashboardBridge.IsAllowedDashboardOrigin(e.Source))";
        const string read = "e.TryGetWebMessageAsString()";
        var gateAt = body.IndexOf(gate, StringComparison.Ordinal);
        var textAt = body.IndexOf(read, StringComparison.Ordinal);

        Assert.True(gateAt >= 0, "the origin gate is missing");
        Assert.True(textAt >= 0, "the handler no longer reads the message");
        Assert.Equal(1, Count(body, read));
        Assert.True(gateAt < textAt, "the text is read before the origin gate");

        Assert.Contains("return;", body.Substring(gateAt, textAt - gateAt));
        Assert.DoesNotMatch(@"(?<!Post)WebMessageAsJson", body);
    }

    [Fact]
    public void DashboardOrigin_NullAndForeignHosts_AreRejected()
    {
        Assert.False(DashboardBridge.IsAllowedDashboardOrigin(null));
        Assert.False(DashboardBridge.IsAllowedDashboardOrigin("https://evil.example/"));
        Assert.False(DashboardBridge.IsAllowedDashboardOrigin("http://evil.example:5599/"));
    }

    [Fact]
    public void ViewBridge_OnlyAnAdmittedDecision_ReachesTheDispatcher()
    {
        var body = MethodBody(RpcAdmissionTests.ReadApp("Ui", "ViewBridge.cs"), "internal async Task<string?> HandleV1Async(");

        const string guard = "if (kind != RpcAdmitKind.Admitted)";
        var guardAt = body.IndexOf(guard, StringComparison.Ordinal);
        var dispatchAt = body.IndexOf("_gateway.DispatchAsync(text", StringComparison.Ordinal);

        Assert.True(guardAt >= 0, "the fail-closed guard is missing");
        Assert.DoesNotContain("switch", body);
        Assert.True(guardAt < dispatchAt, "the dispatch runs before the guard");
        Assert.Contains("return null;", body.Substring(guardAt, dispatchAt - guardAt));
    }

    [Fact]
    public void RpcAdmitKind_HasOnlyTheThreeKindsOfAdmitText()
    {
        Assert.Equal(
            new[] { "Admitted", "Oversized", "RateLimited" },
            Enum.GetNames<RpcAdmitKind>().OrderBy(n => n, StringComparer.Ordinal).ToArray());
    }

    [Fact]
    public void StoreBridge_IsGone_BecauseNoPurchaseSurfaceExists()
    {
        Assert.ThrowsAny<System.IO.IOException>(
            () => RpcAdmissionTests.ReadApp("Store", "StoreDashboardBridge.cs"));
    }
}
