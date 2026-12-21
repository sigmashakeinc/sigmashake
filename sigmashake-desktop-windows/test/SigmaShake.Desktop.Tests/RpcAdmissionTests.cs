using SigmaShake.Desktop.Rpc;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class RpcAdmissionTests
{
    private const string Host = "app.sigmashake.local";

    private static RpcRateLimiter Limiter(int capacity = 40, long now = 0) =>
        new(capacity, refillPerSecond: 1, nowMs: () => now);

    [Theory]
    [InlineData("http://app.sigmashake.local/")]
    [InlineData("https://127.0.0.1:5600/")]
    [InlineData("https://localhost/")]
    [InlineData("https://app.sigmashake.local.evil.example/")]
    [InlineData("https://evilapp.sigmashake.local/")]
    [InlineData("file:///C:/x.html")]
    [InlineData("about:blank")]
    [InlineData("")]
    [InlineData(null)]
    public void IsAllowedOrigin_ForeignOrigin_IsRefused(string? source)
    {
        Assert.False(RpcAdmission.IsAllowedOrigin(source, Host));
    }

    [Fact]
    public void IsAllowedOrigin_IsCaseInsensitiveOnTheHost_AndRequiresHttps()
    {
        Assert.True(RpcAdmission.IsAllowedOrigin("https://app.sigmashake.local/setup/index.html", Host));
        Assert.True(RpcAdmission.IsAllowedOrigin("https://APP.SigmaShake.Local/x", Host));
        Assert.False(RpcAdmission.IsAllowedOrigin("http://app.sigmashake.local/x", Host));
    }

    [Fact]
    public void AdmitText_AtTheCap_IsAdmitted_AndOverTheCapIsOversizedWithNoToken()
    {
        var limiter = Limiter(capacity: 1);

        Assert.Equal(RpcAdmitKind.Oversized, RpcAdmission.AdmitText(new string('a', 11), 10, limiter));
        Assert.Equal(RpcAdmitKind.Admitted, RpcAdmission.AdmitText(new string('a', 10), 10, limiter));
        Assert.Equal(RpcAdmitKind.RateLimited, RpcAdmission.AdmitText("a", 10, limiter));
    }

    [Fact]
    public void AdmitText_OverTheCap_IsRefusedBeforeAnyParse()
    {
        var text = new string('a', RpcLimits.MaxMessageChars + 1);

        Assert.Equal(RpcAdmitKind.Oversized, RpcAdmission.AdmitText(text, RpcLimits.MaxMessageChars, Limiter()));
    }

    [Fact]
    public void AdmitText_TheDashboardCapAdmitsWhatTheViewBridgeCapRefuses()
    {
        var text = new string('a', RpcLimits.MaxMessageChars + 1);

        Assert.Equal(RpcAdmitKind.Admitted, RpcAdmission.AdmitText(text, RpcLimits.MaxSsfwMessageChars, Limiter()));
        Assert.Equal(RpcAdmitKind.Oversized, RpcAdmission.AdmitText(text, RpcLimits.MaxMessageChars, Limiter()));
    }

    [Fact]
    public void AdmitText_AFlood_IsAdmittedUpToTheBurst_ThenRefused_ThenRefills()
    {
        long now = 0;
        var limiter = new RpcRateLimiter(capacity: 3, refillPerSecond: 2, nowMs: () => now);

        for (var n = 0; n < 3; n++)
        {
            Assert.Equal(RpcAdmitKind.Admitted, RpcAdmission.AdmitText("{}", 10, limiter));
        }

        Assert.Equal(RpcAdmitKind.RateLimited, RpcAdmission.AdmitText("{}", 10, limiter));

        now = 500;
        Assert.Equal(RpcAdmitKind.Admitted, RpcAdmission.AdmitText("{}", 10, limiter));
        Assert.Equal(RpcAdmitKind.RateLimited, RpcAdmission.AdmitText("{}", 10, limiter));
    }

    [Fact]
    public void AdmitText_ThousandRequestsInOneInstant_ReachAtMostTheBurstOfAHandler()
    {
        var limiter = RpcRateLimiter.CreateDefault();
        var admitted = 0;

        for (var n = 0; n < 1000; n++)
        {
            if (RpcAdmission.AdmitText("{}", 10, limiter) == RpcAdmitKind.Admitted)
            {
                admitted++;
            }
        }

        Assert.InRange(admitted, RpcLimits.BurstRequests, RpcLimits.BurstRequests + 40);
    }

    [Fact]
    public void ViewBridge_AsksTheAdmissionPipeline_BeforeTheGatewayDispatch()
    {
        var src = ReadApp("Ui", "ViewBridge.cs");

        const string call = "RpcAdmission.AdmitText(text, RpcLimits.MaxMessageChars, _limiter)";
        Assert.Contains(call, src);
        Assert.DoesNotContain("MaxSsfwMessageChars", src);
        Assert.Contains("RpcAdmission.IsAllowedOrigin(source, WebHost.VirtualHost)", src);

        Assert.DoesNotContain("RpcLimits.IsOversized(", src);
        Assert.DoesNotContain("RpcLimits.IsOversizedSsfw(", src);
        Assert.DoesNotContain(".TryAcquire(", src);

        var origin = src.IndexOf("if (!IsAllowedMessageOrigin(source))", StringComparison.Ordinal);
        var decision = src.IndexOf(call, StringComparison.Ordinal);
        var dispatch = src.IndexOf("_gateway.DispatchAsync(text", StringComparison.Ordinal);
        Assert.InRange(origin, 0, decision - 1);
        Assert.InRange(decision, 0, dispatch - 1);
    }

    [Fact]
    public void SetupAndWizardWindows_RegisterOnlyTheirOwnHandlerClass()
    {
        var setup = ReadApp("Ui", "SetupWindow.cs");
        var wizard = ReadApp("Ui", "WizardWindow.cs");

        Assert.Contains("new SetupRpcHandler(host,", setup);
        Assert.Contains("_handler.Register(bridge);", setup);
        Assert.DoesNotContain("WizardRpcHandler", setup);

        Assert.Contains("new WizardRpcHandler(host)", wizard);
        Assert.Contains("_handler.Register(bridge);", wizard);
        Assert.DoesNotContain("SetupRpcHandler", wizard);
    }

    internal static string ReadApp(params string[] parts)
    {
        var dir = AppContext.BaseDirectory;
        for (var i = 0; i < 12 && dir is not null; i++)
        {
            if (File.Exists(Path.Combine(dir, "SigmaShakeDesktop.sln")))
            {
                var segments = new List<string> { dir, "src", "SigmaShake.Desktop" };
                segments.AddRange(parts);
                return File.ReadAllText(Path.Combine(segments.ToArray()));
            }

            dir = Path.GetDirectoryName(dir);
        }

        throw new InvalidOperationException("project root (SigmaShakeDesktop.sln) not found");
    }
}
