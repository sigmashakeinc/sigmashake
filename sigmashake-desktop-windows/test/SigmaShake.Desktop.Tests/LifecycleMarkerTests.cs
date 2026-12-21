using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Threading.Tasks;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using Xunit;

namespace SigmaShake.Desktop.Tests;

[Collection("DaemonPorts")]
public sealed class LifecycleMarkerTests
{
    private static void WriteMarker(TempHomeScope home, string json)
    {
        File.WriteAllText(home.Path("lifecycle.json"), json);
    }

    private static string NormalJson() =>
        """
        {"schema_version":1,"state":"NORMAL","operation_id":"","actor":"","updated_at":"2026-07-25T00:00:00Z"}
        """;

    private static string StateJson(string state) =>
        $$"""
        {"schema_version":1,"state":"{{state}}","operation_id":"op-123","actor":"cli-uninstall","updated_at":"2026-07-25T00:00:00Z","recovery_detail":"in progress"}
        """;

    [Fact]
    public void ReadForAdoptSpawn_MissingMarker_IsLegacyNormal()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("lifecycle-missing");

            var result = LifecycleMarker.ReadForAdoptSpawn();

            Assert.True(result.MayAdoptOrSpawn);
            Assert.False(result.FailClosed);
            Assert.Equal(LifecycleMarker.StateNormal, result.State);
        }
    }

    [Fact]
    public void ReadForAdoptSpawn_NormalState_AllowsAdoptSpawn()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("lifecycle-normal");
            WriteMarker(home, NormalJson());

            var result = LifecycleMarker.ReadForAdoptSpawn();

            Assert.True(result.MayAdoptOrSpawn);
            Assert.False(result.FailClosed);
            Assert.Equal(LifecycleMarker.StateNormal, result.State);
        }
    }

    [Theory]
    [InlineData("QUIESCING")]
    [InlineData("REMOVED")]
    [InlineData("REINSTALLING")]
    public void ReadForAdoptSpawn_NonNormalRecognizedState_RefusesAdoptSpawn(string state)
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope($"lifecycle-{state.ToLowerInvariant()}");
            WriteMarker(home, StateJson(state));

            var result = LifecycleMarker.ReadForAdoptSpawn();

            Assert.False(result.MayAdoptOrSpawn);
            Assert.False(result.FailClosed);
            Assert.Equal(state, result.State);
            Assert.False(string.IsNullOrWhiteSpace(result.Message));
            Assert.Contains(state, result.Message);
        }
    }

    [Fact]
    public void ReadForAdoptSpawn_MalformedJson_FailsClosed()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("lifecycle-malformed");
            WriteMarker(home, "{ not valid json ][");

            var result = LifecycleMarker.ReadForAdoptSpawn();

            Assert.False(result.MayAdoptOrSpawn);
            Assert.True(result.FailClosed);
            Assert.Null(result.State);
            Assert.Contains("ssg doctor --fix", result.Message);
        }
    }

    [Fact]
    public void ReadForAdoptSpawn_UnknownSchemaVersion_FailsClosed()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("lifecycle-badschema");
            WriteMarker(home, """{"schema_version":99,"state":"NORMAL"}""");

            var result = LifecycleMarker.ReadForAdoptSpawn();

            Assert.False(result.MayAdoptOrSpawn);
            Assert.True(result.FailClosed);
            Assert.Contains("ssg doctor --fix", result.Message);
        }
    }

    [Fact]
    public void ReadForAdoptSpawn_MissingSchemaVersion_FailsClosed()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("lifecycle-noschema");
            WriteMarker(home, """{"state":"NORMAL"}""");

            var result = LifecycleMarker.ReadForAdoptSpawn();

            Assert.False(result.MayAdoptOrSpawn);
            Assert.True(result.FailClosed);
        }
    }

    [Fact]
    public void ReadForAdoptSpawn_UnknownState_FailsClosed()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("lifecycle-unknownstate");
            WriteMarker(home, """{"schema_version":1,"state":"BOGUS"}""");

            var result = LifecycleMarker.ReadForAdoptSpawn();

            Assert.False(result.MayAdoptOrSpawn);
            Assert.True(result.FailClosed);
            Assert.Contains("ssg doctor --fix", result.Message);
        }
    }

    [Fact]
    public void ReadForAdoptSpawn_JsonNotAnObject_FailsClosed()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("lifecycle-notobject");
            WriteMarker(home, "[1,2,3]");

            var result = LifecycleMarker.ReadForAdoptSpawn();

            Assert.False(result.MayAdoptOrSpawn);
            Assert.True(result.FailClosed);
        }
    }

    [Fact]
    public async Task StartAsync_LifecycleMarkerBlocks_ThrowsLifecycleBlockedException_BeforeAnySpawn()
    {
        var spawnCalled = false;
        var mgr = new DaemonManager
        {
            ReadLifecycleMarker = () => new LifecycleMarker.ReadResult(
                MayAdoptOrSpawn: false,
                FailClosed: false,
                State: LifecycleMarker.StateQuiescing,
                Message: "SigmaShake governance is currently being uninstalled (lifecycle state QUIESCING)."),
            SpawnProcess = (exe, args, e, cwd, label) =>
            {
                spawnCalled = true;
                throw new InvalidOperationException("must not spawn while lifecycle-blocked");
            },
        };

        var ex = await Assert.ThrowsAsync<LifecycleBlockedException>(
            () => mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>()));

        Assert.False(spawnCalled);
        Assert.Equal(LifecycleMarker.StateQuiescing, ex.State);
        Assert.False(ex.FailClosed);
        Assert.Contains("QUIESCING", ex.Message);
    }

    [Fact]
    public async Task StartAsync_LifecycleMarkerFailClosed_ThrowsLifecycleBlockedException_WithDoctorFixHint()
    {
        var mgr = new DaemonManager
        {
            ReadLifecycleMarker = () => new LifecycleMarker.ReadResult(
                MayAdoptOrSpawn: false,
                FailClosed: true,
                State: null,
                Message: "The SigmaShake lifecycle marker (lifecycle.json) is unreadable or corrupt. " +
                         "Run \"ssg doctor --fix\" to repair it."),
            SpawnProcess = (exe, args, e, cwd, label) =>
                throw new InvalidOperationException("must not spawn on a fail-closed marker"),
        };

        var ex = await Assert.ThrowsAsync<LifecycleBlockedException>(
            () => mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>()));

        Assert.Null(ex.State);
        Assert.True(ex.FailClosed);
        Assert.Contains("ssg doctor --fix", ex.Message);
    }

    [Fact]
    public async Task StartAsync_LifecycleMarkerNormal_DoesNotThrowLifecycleBlocked_ProceedsToSpawn()
    {
        var tracked = new List<Process>();
        try
        {
            DaemonHandles handles;
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("lifecycle-start-normal");
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                env.Set("SSG_DAEMON_PID", Path.Combine(home.HomeDir, "evald.pid"));
                env.Set("SSG_DAEMON_SOCKET", Path.Combine(home.HomeDir, "evald.sock"));

                var mgr = new DaemonManager
                {
                    BundledVersionProbe = _ => "9.9.9",
                    ScanPorts = _ => Task.FromResult(
                        new DaemonManager.ScanResult(null, Array.Empty<int>())),
                    SuperviseChild = _ => true,
                    FindFreePort = () => Task.FromResult<int?>(5599),
                    WaitForPort = _ => Task.FromResult(true),
                    SpawnProcess = (exe, args, e, cwd, label) =>
                    {
                        var psi = new ProcessStartInfo("cmd.exe", "/c exit 0")
                        {
                            UseShellExecute = false,
                            CreateNoWindow = true,
                            RedirectStandardOutput = true,
                            RedirectStandardError = true,
                        };
                        var p = Process.Start(psi)!;
                        tracked.Add(p);
                        return new SpawnResult(true, p, null);
                    },
                };

                handles = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());
            }

            Assert.Equal(5599, handles.DashboardPort);
            Assert.False(handles.Adopted);
        }
        finally
        {
            foreach (var p in tracked)
            {
                try { if (!p.HasExited) p.Kill(entireProcessTree: true); } catch { }
                try { p.Dispose(); } catch { }
            }
        }

        await Task.CompletedTask;
    }
}
