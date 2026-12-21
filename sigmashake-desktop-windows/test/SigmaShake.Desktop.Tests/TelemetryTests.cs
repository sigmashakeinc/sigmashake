using System;
using System.Collections.Generic;
using System.Globalization;
using System.Net;
using System.Net.Http;
using System.Text;
using System.Text.Json;
using System.Threading;
using System.Threading.Tasks;
using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class TelemetryTests
{

    private sealed class FakeHandler : HttpMessageHandler
    {
        private readonly Func<int, Task<HttpResponseMessage>> _respond;
        private readonly object _gate = new();
        private readonly List<byte[]> _bodies = new();

        public FakeHandler(Func<int, Task<HttpResponseMessage>> respond) => _respond = respond;

        public static FakeHandler Fixed(HttpStatusCode status, string body = "") =>
            new(_ => Task.FromResult(new HttpResponseMessage(status)
            {
                Content = new StringContent(body, Encoding.UTF8, "application/json"),
            }));

        public int RequestCount { get { lock (_gate) { return _bodies.Count; } } }

        public byte[] BodyAt(int oneBasedIndex)
        {
            lock (_gate) { return _bodies[oneBasedIndex - 1]; }
        }

        protected override async Task<HttpResponseMessage> SendAsync(
            HttpRequestMessage request, CancellationToken cancellationToken)
        {
            var body = request.Content is null
                ? Array.Empty<byte>()
                : await request.Content.ReadAsByteArrayAsync(cancellationToken).ConfigureAwait(false);
            int index;
            lock (_gate) { _bodies.Add(body); index = _bodies.Count; }
            return await _respond(index).ConfigureAwait(false);
        }
    }

    private const int FlushWaitMs = 20_000;

    private static readonly TimeSpan GateHoldLimit = TimeSpan.FromMilliseconds(FlushWaitMs * 2);

    private static void Eventually(Func<bool> condition, int timeoutMs = FlushWaitMs)
    {
        var clock = System.Diagnostics.Stopwatch.StartNew();
        while (clock.ElapsedMilliseconds < timeoutMs)
        {
            if (condition()) return;
            Thread.Sleep(5);
        }
        Assert.True(condition(), "condition was not met before timeout");
    }

    private static Telemetry MakeEnabled(
        FakeHandler handler,
        int flushThreshold = 1,
        TimeSpan? flushInterval = null,
        int? maxRequestBytesOverride = null,
        int? maxResponseBytesOverride = null,
        Func<string>? nowUnixNano = null) =>
        new(
            "https://otel.internal.example/base",
            handler,
            flushInterval ?? TimeSpan.FromMinutes(10),
            flushThreshold,
            maxRequestBytesOverride,
            maxResponseBytesOverride,
            nowUnixNano);

    [Fact]
    public void OffByDefault_EveryCallIsANoOp_NoHttpEverHappens()
    {
        lock (TestEnv.EnvGate)
        {
            using var envScope = new EnvScope("SSG_OTEL_ENDPOINT");
            envScope.Set("SSG_OTEL_ENDPOINT", null);

            var handler = FakeHandler.Fixed(HttpStatusCode.OK);
            using var telemetry = new Telemetry(endpointOverride: null, handler: handler, flushThreshold: 1);

            telemetry.Emit(TelemetryEvent.AppStart, "1.2.3", 5, daemonHealthy: true);
            telemetry.Emit(TelemetryEvent.AppStop, daemonHealthy: false);
            telemetry.EmitCrash("System.NullReferenceException", terminating: true);
            telemetry.Shutdown();

            Assert.Equal(0, handler.RequestCount);
            Assert.Equal(new TelemetryStats(0, 0, 0), telemetry.Stats());
        }
    }

    [Fact]
    public void ResolveEndpoint_StaysNullWhenSsgOtelEndpointIsUnsetInThisProcess()
    {
        lock (TestEnv.EnvGate)
        {
            using var envScope = new EnvScope("SSG_OTEL_ENDPOINT");
            envScope.Set("SSG_OTEL_ENDPOINT", null);

            Assert.True(string.IsNullOrEmpty(Environment.GetEnvironmentVariable("SSG_OTEL_ENDPOINT")));
            Assert.Null(Telemetry.ResolveEndpoint(null));
        }
    }

    [Theory]
    [InlineData(null)]
    [InlineData("")]
    [InlineData("   ")]
    [InlineData("not-a-url")]
    [InlineData("/relative/path")]
    [InlineData("ftp://otel.internal.example")]
    [InlineData("file:///tmp/not-allowed")]
    [InlineData("https://")]
    public void ResolveEndpoint_RejectsEverythingButAnAbsoluteHttpOrHttpsUrl(string? candidate)
    {
        lock (TestEnv.EnvGate)
        {
            using var envScope = new EnvScope("SSG_OTEL_ENDPOINT");
            envScope.Set("SSG_OTEL_ENDPOINT", null);

            Assert.Null(Telemetry.ResolveEndpoint(candidate));
        }
    }

    [Theory]
    [InlineData("https://otel.internal.example/base")]
    [InlineData("http://127.0.0.1:4318")]
    public void ResolveEndpoint_AcceptsAbsoluteHttpAndHttpsUrls(string candidate)
    {
        Assert.NotNull(Telemetry.ResolveEndpoint(candidate));
    }

    [Fact]
    public void InvalidEndpointOverride_StaysFullyOff()
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.OK);
        using var telemetry = new Telemetry(endpointOverride: "file:///tmp/not-allowed", handler: handler, flushThreshold: 1);

        telemetry.Emit(TelemetryEvent.Other, "1", 1, daemonHealthy: false);
        telemetry.Shutdown();

        Assert.Equal(0, handler.RequestCount);
        Assert.Equal(new TelemetryStats(0, 0, 0), telemetry.Stats());
    }

    [Fact]
    public void RealEnvironmentVariable_EnablesTheProductionConstructorPath()
    {
        lock (TestEnv.EnvGate)
        {
            using var scope = new EnvScope("SSG_OTEL_ENDPOINT");
            scope.Set("SSG_OTEL_ENDPOINT", "https://otel.internal.example/env");

            var handler = FakeHandler.Fixed(HttpStatusCode.OK);
            using var telemetry = new Telemetry(endpointOverride: null, handler: handler, flushThreshold: 1);

            telemetry.Emit(TelemetryEvent.AppStart, "1.0.0", 0, daemonHealthy: false);
            Eventually(() => handler.RequestCount == 1);
            telemetry.Shutdown();

            Assert.Equal(1, telemetry.Stats().Exported);
        }
    }

    [Fact]
    public void LifecycleEvent_ProducesTheGoldenOtlpShapeAndExactlyTheFourAllowlistedAttributes()
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.OK);
        using var telemetry = MakeEnabled(handler, nowUnixNano: () => "1700000000000000000");

        telemetry.Emit(TelemetryEvent.AppStart, "1.2.3-beta+4", 42, daemonHealthy: false);
        Eventually(() => handler.RequestCount == 1);
        telemetry.Shutdown();

        using var doc = JsonDocument.Parse(handler.BodyAt(1));
        var root = doc.RootElement;
        Assert.Equal(new[] { "resourceLogs" }, EnumerateKeys(root));

        var resourceLog = root.GetProperty("resourceLogs")[0];
        var resourceAttrs = resourceLog.GetProperty("resource").GetProperty("attributes");
        Assert.Equal("sigmashake-desktop-windows", StringValue(resourceAttrs, "service.name"));
        Assert.Equal("1.2.3-beta+4", StringValue(resourceAttrs, "service.version"));

        var scopeLog = resourceLog.GetProperty("scopeLogs")[0];
        Assert.Equal("sigmashake-desktop-windows", scopeLog.GetProperty("scope").GetProperty("name").GetString());

        var record = scopeLog.GetProperty("logRecords")[0];
        Assert.Equal("1700000000000000000", record.GetProperty("timeUnixNano").GetString());
        Assert.Equal(9, record.GetProperty("severityNumber").GetInt32());
        Assert.Equal("appStart", record.GetProperty("body").GetProperty("stringValue").GetString());

        var attrs = record.GetProperty("attributes");
        var keys = new HashSet<string>();
        foreach (var a in attrs.EnumerateArray()) keys.Add(a.GetProperty("key").GetString()!);
        Assert.Equal(new HashSet<string> { "appVersion", "os", "uptimeS", "daemonHealthy" }, keys);
        Assert.Equal("1.2.3-beta+4", StringValue(attrs, "appVersion"));
        Assert.Equal("win32", StringValue(attrs, "os"));
        Assert.Equal("42", IntValue(attrs, "uptimeS"));
        Assert.Equal(false, BoolValue(attrs, "daemonHealthy"));
    }

    [Fact]
    public void CrashRecord_AddsExceptionTypeAndTerminating_AtErrorSeverity()
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.OK);
        using var telemetry = MakeEnabled(handler);

        telemetry.EmitCrash("System.NullReferenceException", terminating: true);
        Eventually(() => handler.RequestCount == 1);
        telemetry.Shutdown();

        using var doc = JsonDocument.Parse(handler.BodyAt(1));
        var record = doc.RootElement.GetProperty("resourceLogs")[0]
            .GetProperty("scopeLogs")[0].GetProperty("logRecords")[0];
        Assert.Equal(17, record.GetProperty("severityNumber").GetInt32());
        Assert.Equal("other", record.GetProperty("body").GetProperty("stringValue").GetString());

        var attrs = record.GetProperty("attributes");
        var keys = new HashSet<string>();
        foreach (var a in attrs.EnumerateArray()) keys.Add(a.GetProperty("key").GetString()!);
        Assert.Equal(
            new HashSet<string> { "appVersion", "os", "uptimeS", "daemonHealthy", "exceptionType", "terminating" },
            keys);
        Assert.Equal("System.NullReferenceException", StringValue(attrs, "exceptionType"));
        Assert.Equal(true, BoolValue(attrs, "terminating"));
    }

    [Fact]
    public void EmitCrash_WhenOff_NeverTouchesTheEndpoint()
    {
        lock (TestEnv.EnvGate)
        {
            using var envScope = new EnvScope("SSG_OTEL_ENDPOINT");
            envScope.Set("SSG_OTEL_ENDPOINT", null);

            var handler = FakeHandler.Fixed(HttpStatusCode.OK);
            using var telemetry = new Telemetry(endpointOverride: null, handler: handler, flushThreshold: 1);
            telemetry.EmitCrash("System.Exception", terminating: false);
            telemetry.Shutdown();
            Assert.Equal(0, handler.RequestCount);
        }
    }

    [Theory]
    [InlineData(TelemetryEvent.AppStart, "appStart")]
    [InlineData(TelemetryEvent.AppStop, "appStop")]
    [InlineData(TelemetryEvent.DaemonAdopted, "daemonAdopted")]
    [InlineData(TelemetryEvent.DaemonSpawned, "daemonSpawned")]
    [InlineData(TelemetryEvent.DaemonUnhealthy, "daemonUnhealthy")]
    [InlineData(TelemetryEvent.UpdateCheck, "updateCheck")]
    [InlineData(TelemetryEvent.Other, "other")]
    public void EveryVocabularyEvent_SerializesToItsExactCamelCaseName(TelemetryEvent evt, string expected)
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.OK);
        using var telemetry = MakeEnabled(handler);

        telemetry.Emit(evt, "1", 0, daemonHealthy: false);
        Eventually(() => handler.RequestCount == 1);
        telemetry.Shutdown();

        using var doc = JsonDocument.Parse(handler.BodyAt(1));
        var body = doc.RootElement.GetProperty("resourceLogs")[0].GetProperty("scopeLogs")[0]
            .GetProperty("logRecords")[0].GetProperty("body").GetProperty("stringValue").GetString();
        Assert.Equal(expected, body);
    }

    [Fact]
    public void UndefinedEnumValue_NormalizesToOther_NotAnArbitraryLabel()
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.OK);
        using var telemetry = MakeEnabled(handler);

        telemetry.Emit((TelemetryEvent)123, "1", 0, daemonHealthy: false);
        Eventually(() => handler.RequestCount == 1);
        telemetry.Shutdown();

        using var doc = JsonDocument.Parse(handler.BodyAt(1));
        var body = doc.RootElement.GetProperty("resourceLogs")[0].GetProperty("scopeLogs")[0]
            .GetProperty("logRecords")[0].GetProperty("body").GetProperty("stringValue").GetString();
        Assert.Equal("other", body);
    }

    [Theory]
    [InlineData("https://secret.example/leak-a-path")]
    [InlineData("C:\\Users\\user\\secret.txt")]
    [InlineData("has spaces")]
    [InlineData("")]
    [InlineData(null)]
    public void HostileOrEmptyAppVersion_CollapsesToUnknown(string? version)
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.OK);
        using var telemetry = MakeEnabled(handler);

        telemetry.Emit(TelemetryEvent.Other, version!, 0, daemonHealthy: false);
        Eventually(() => handler.RequestCount == 1);
        telemetry.Shutdown();

        using var doc = JsonDocument.Parse(handler.BodyAt(1));
        var attrs = doc.RootElement.GetProperty("resourceLogs")[0].GetProperty("scopeLogs")[0]
            .GetProperty("logRecords")[0].GetProperty("attributes");
        Assert.Equal("unknown", StringValue(attrs, "appVersion"));
    }

    [Theory]
    [InlineData("System.NullReferenceException")]
    [InlineData("SigmaShake.Desktop.Daemon.SpawnFailedException")]
    public void WellFormedClrTypeName_PassesThroughUnchanged(string typeName)
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.OK);
        using var telemetry = MakeEnabled(handler);

        telemetry.EmitCrash(typeName, terminating: false);
        Eventually(() => handler.RequestCount == 1);
        telemetry.Shutdown();

        using var doc = JsonDocument.Parse(handler.BodyAt(1));
        var attrs = doc.RootElement.GetProperty("resourceLogs")[0].GetProperty("scopeLogs")[0]
            .GetProperty("logRecords")[0].GetProperty("attributes");
        Assert.Equal(typeName, StringValue(attrs, "exceptionType"));
    }

    [Theory]
    [InlineData("https://attacker.example/exfiltrate?data=secret")]
    [InlineData("Message: user@example.com failed at C:\\secret\\path")]
    [InlineData(null)]
    public void HostileOrMissingExceptionTypeName_CollapsesToUnknown(string? typeName)
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.OK);
        using var telemetry = MakeEnabled(handler);

        telemetry.EmitCrash(typeName, terminating: false);
        Eventually(() => handler.RequestCount == 1);
        telemetry.Shutdown();

        using var doc = JsonDocument.Parse(handler.BodyAt(1));
        var attrs = doc.RootElement.GetProperty("resourceLogs")[0].GetProperty("scopeLogs")[0]
            .GetProperty("logRecords")[0].GetProperty("attributes");
        Assert.Equal("unknown", StringValue(attrs, "exceptionType"));
    }

    [Fact]
    public void NegativeUptime_ClampsToZero()
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.OK);
        using var telemetry = MakeEnabled(handler);

        telemetry.Emit(TelemetryEvent.Other, "1", -99, daemonHealthy: false);
        Eventually(() => handler.RequestCount == 1);
        telemetry.Shutdown();

        using var doc = JsonDocument.Parse(handler.BodyAt(1));
        var attrs = doc.RootElement.GetProperty("resourceLogs")[0].GetProperty("scopeLogs")[0]
            .GetProperty("logRecords")[0].GetProperty("attributes");
        Assert.Equal("0", IntValue(attrs, "uptimeS"));
    }

    [Fact]
    public void ConvenienceOverload_FillsInAppVersionAndUptime_AndNeverThrows()
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.OK);
        using var telemetry = MakeEnabled(handler);

        var ex = Record.Exception(() => telemetry.Emit(TelemetryEvent.UpdateCheck, daemonHealthy: true));
        Assert.Null(ex);
        Eventually(() => handler.RequestCount == 1);
        telemetry.Shutdown();
        Assert.Equal(1, telemetry.Stats().Exported);
    }

    [Fact]
    public void BufferDropsAt256WhileOneFlushIsInFlight()
    {
        var release = new SemaphoreSlim(0, 1);
        var handler = new FakeHandler(async index =>
        {
            if (index == 1)
            {
                await release.WaitAsync(GateHoldLimit).ConfigureAwait(false);
            }
            return new HttpResponseMessage(HttpStatusCode.OK) { Content = new StringContent("") };
        });
        using var telemetry = MakeEnabled(handler, flushThreshold: 1);

        telemetry.Emit(TelemetryEvent.AppStart, "1", 1, daemonHealthy: false);
        Eventually(() => handler.RequestCount == 1);

        for (var i = 0; i < 257; i++)
        {
            telemetry.Emit(TelemetryEvent.Other, "1", 2, daemonHealthy: true);
        }

        Eventually(() => telemetry.Stats().Dropped == 1);
        Assert.Equal(1, handler.RequestCount);

        release.Release();
        telemetry.Shutdown();

        Assert.Equal(new TelemetryStats(257, 1, 0), telemetry.Stats());
    }

    [Fact]
    public void OnlyOneFlushCanBeInFlightAtOnce()
    {
        var release = new SemaphoreSlim(0, 1);
        var handler = new FakeHandler(async index =>
        {
            if (index == 1)
            {
                await release.WaitAsync(GateHoldLimit).ConfigureAwait(false);
            }
            return new HttpResponseMessage(HttpStatusCode.OK) { Content = new StringContent("") };
        });
        using var telemetry = MakeEnabled(handler, flushThreshold: 1);

        telemetry.Emit(TelemetryEvent.AppStart, "1", 1, daemonHealthy: false);
        Eventually(() => handler.RequestCount == 1);

        telemetry.Emit(TelemetryEvent.AppStop, "1", 2, daemonHealthy: true);
        Thread.Sleep(150);
        Assert.Equal(1, handler.RequestCount);

        release.Release();
        telemetry.Shutdown();
        Assert.Equal(2, handler.RequestCount);
    }

    [Fact]
    public void EmitAfterShutdown_IsDroppedAndStaysBounded()
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.OK);
        using var telemetry = MakeEnabled(handler, flushThreshold: 256, flushInterval: TimeSpan.FromMinutes(10));

        telemetry.Emit(TelemetryEvent.AppStop, "1", 1, daemonHealthy: true);
        telemetry.Shutdown();
        Assert.Equal(1, telemetry.Stats().Exported);

        telemetry.Emit(TelemetryEvent.Other, "1", 2, daemonHealthy: false);
        telemetry.Shutdown();

        Assert.Equal(new TelemetryStats(1, 1, 0), telemetry.Stats());
    }

    [Fact]
    public void ShutdownDrainsABelowThresholdBatch()
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.OK);
        using var telemetry = MakeEnabled(handler, flushThreshold: 256, flushInterval: TimeSpan.FromMinutes(10));

        telemetry.Emit(TelemetryEvent.AppStop, "1.0.0", 8, daemonHealthy: true);
        Assert.Equal(0, handler.RequestCount);

        telemetry.Shutdown();

        Assert.Equal(1, handler.RequestCount);
        Assert.Equal(1, telemetry.Stats().Exported);
    }

    [Fact]
    public void TimerDrivenFlushEventuallyFiresWithoutHittingTheThreshold()
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.OK);
        using var telemetry = MakeEnabled(handler, flushThreshold: 256, flushInterval: TimeSpan.FromMilliseconds(15));

        telemetry.Emit(TelemetryEvent.UpdateCheck, "1", 0, daemonHealthy: true);
        Eventually(() => telemetry.Stats().Exported == 1);
        telemetry.Shutdown();
    }

    [Fact]
    public void NonSuccessStatus_DropsTheWholeBatch()
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.ServiceUnavailable);
        using var telemetry = MakeEnabled(handler);

        telemetry.Emit(TelemetryEvent.Other, "1", 1, daemonHealthy: false);
        Eventually(() => telemetry.Stats().Dropped == 1);
        telemetry.Shutdown();

        Assert.Equal(new TelemetryStats(0, 1, 0), telemetry.Stats());
    }

    [Fact]
    public void TransportFailure_DropsTheBatchAndKeepsTheLoopAlive()
    {
        var first = true;
        var handler = new FakeHandler(_ =>
        {
            if (first)
            {
                first = false;
                throw new HttpRequestException("simulated connect failure");
            }
            return Task.FromResult(new HttpResponseMessage(HttpStatusCode.OK) { Content = new StringContent("") });
        });
        using var telemetry = MakeEnabled(handler);

        telemetry.Emit(TelemetryEvent.Other, "1", 1, daemonHealthy: false);
        Eventually(() => telemetry.Stats().Dropped == 1);

        telemetry.Emit(TelemetryEvent.Other, "1", 2, daemonHealthy: false);
        Eventually(() => telemetry.Stats().Exported == 1);

        telemetry.Shutdown();
        Assert.Equal(new TelemetryStats(1, 1, 0), telemetry.Stats());
    }

    [Fact]
    public void PartialSuccess_StringForm_CountsRejectedRecords()
    {
        var handler = FakeHandler.Fixed(
            HttpStatusCode.OK,
            "{\"partialSuccess\":{\"rejectedLogRecords\":\"1\",\"errorMessage\":\"ignored\"}}");
        using var telemetry = MakeEnabled(handler, flushThreshold: 2);

        telemetry.Emit(TelemetryEvent.DaemonAdopted, "1", 1, daemonHealthy: true);
        telemetry.Emit(TelemetryEvent.DaemonSpawned, "1", 2, daemonHealthy: true);
        Eventually(() => telemetry.Stats().Rejected == 1);
        telemetry.Shutdown();

        Assert.Equal(new TelemetryStats(1, 0, 1), telemetry.Stats());
    }

    [Fact]
    public void PartialSuccess_NumberForm_CountsRejectedRecords()
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.OK, "{\"partialSuccess\":{\"rejectedLogRecords\":2}}");
        using var telemetry = MakeEnabled(handler, flushThreshold: 2);

        telemetry.Emit(TelemetryEvent.DaemonAdopted, "1", 1, daemonHealthy: true);
        telemetry.Emit(TelemetryEvent.DaemonSpawned, "1", 2, daemonHealthy: true);
        Eventually(() => telemetry.Stats().Rejected == 2);
        telemetry.Shutdown();

        Assert.Equal(new TelemetryStats(0, 0, 2), telemetry.Stats());
    }

    [Theory]
    [InlineData("")]
    [InlineData("not json at all")]
    [InlineData("{}")]
    [InlineData("{\"partialSuccess\":{}}")]
    [InlineData("{\"partialSuccess\":{\"rejectedLogRecords\":\"not-a-number\"}}")]
    public void MalformedOrEmptyResponseBody_TreatsEverythingAsExported(string body)
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.OK, body);
        using var telemetry = MakeEnabled(handler);

        telemetry.Emit(TelemetryEvent.Other, "1", 1, daemonHealthy: false);
        Eventually(() => telemetry.Stats().Exported == 1);
        telemetry.Shutdown();

        Assert.Equal(new TelemetryStats(1, 0, 0), telemetry.Stats());
    }

    [Fact]
    public void OversizedRejectedCount_IsClampedToTheBatchSize()
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.OK, "{\"partialSuccess\":{\"rejectedLogRecords\":\"999999\"}}");
        using var telemetry = MakeEnabled(handler);

        telemetry.Emit(TelemetryEvent.Other, "1", 1, daemonHealthy: false);
        Eventually(() => telemetry.Stats().Rejected == 1);
        telemetry.Shutdown();

        Assert.Equal(new TelemetryStats(0, 0, 1), telemetry.Stats());
    }

    [Fact]
    public void ResponseReadIsBounded_AHugeBodyNeverBlowsUpOrHangs()
    {
        var huge = new string('a', 64 * 1024);
        var handler = FakeHandler.Fixed(HttpStatusCode.OK, huge);
        using var telemetry = MakeEnabled(handler, maxResponseBytesOverride: 256);

        telemetry.Emit(TelemetryEvent.Other, "1", 1, daemonHealthy: false);
        Eventually(() => telemetry.Stats().Exported == 1);
        telemetry.Shutdown();
    }

    [Fact]
    public void OversizedRequest_IsDroppedWithoutBeingSent()
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.OK);
        using var telemetry = MakeEnabled(handler, maxRequestBytesOverride: 8);

        telemetry.Emit(TelemetryEvent.Other, "1", 1, daemonHealthy: false);
        Eventually(() => telemetry.Stats().Dropped == 1);
        telemetry.Shutdown();

        Assert.Equal(0, handler.RequestCount);
        Assert.Equal(new TelemetryStats(0, 1, 0), telemetry.Stats());
    }

    [Fact]
    public void MixedAppVersionsInOneBatch_GroupIntoSeparateResourceLogs()
    {
        var handler = FakeHandler.Fixed(HttpStatusCode.OK);
        using var telemetry = MakeEnabled(handler, flushThreshold: 2);

        telemetry.Emit(TelemetryEvent.AppStart, "1.0.0", 0, daemonHealthy: false);
        telemetry.Emit(TelemetryEvent.AppStart, "2.0.0", 0, daemonHealthy: false);
        Eventually(() => handler.RequestCount == 1);
        telemetry.Shutdown();

        using var doc = JsonDocument.Parse(handler.BodyAt(1));
        var groups = doc.RootElement.GetProperty("resourceLogs");
        Assert.Equal(2, groups.GetArrayLength());
    }

    private static IEnumerable<string> EnumerateKeys(JsonElement obj)
    {
        foreach (var p in obj.EnumerateObject()) yield return p.Name;
    }

    private static string? StringValue(JsonElement attributes, string key) =>
        Find(attributes, key)?.GetProperty("value").GetProperty("stringValue").GetString();

    private static string? IntValue(JsonElement attributes, string key) =>
        Find(attributes, key)?.GetProperty("value").GetProperty("intValue").GetString();

    private static bool? BoolValue(JsonElement attributes, string key)
    {
        var found = Find(attributes, key);
        if (found is null) return null;
        return found.Value.GetProperty("value").GetProperty("boolValue").GetBoolean();
    }

    private static JsonElement? Find(JsonElement attributes, string key)
    {
        foreach (var a in attributes.EnumerateArray())
        {
            if (a.GetProperty("key").GetString() == key) return a;
        }
        return null;
    }
}
