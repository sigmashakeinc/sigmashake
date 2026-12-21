#nullable enable

using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Net;
using System.Net.Sockets;
using System.Text;
using System.Threading.Tasks;

using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Rpc;

using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class ChildDaemonSupervisorTests
{
    private static readonly DaemonHandles Ready = new(null, null, 5599, false);

    private sealed class FakeChild : IChildProcess
    {
        public FakeChild(int id) => Id = id;
        public int Id { get; }
        public bool HasExited { get; set; }
        public int? ExitCode { get; set; }
        public int Kills;
        public void Kill()
        {
            Kills++;
            HasExited = true;
        }
    }

    private sealed class Rig
    {
        public readonly List<ChildLaunch> Launches = new();
        public readonly List<string> Logs = new();
        public readonly List<FakeChild> Children = new();
        public readonly List<int> Supervised = new();
        public readonly List<(int pid, int port)> OwnerChecks = new();
        public Func<string, string?> FindBinary = name => @"C:\app\binaries\" + name;
        public readonly HashSet<string> Listening = new();

        public Func<ChildDaemonSpec, ChildProbe> Probe = null!;
        public Func<int, bool> Bindable = _ => true;
        public Func<bool> Ready_ = () => true;
        public Func<bool> OwnerOk = () => true;
        public Func<int, IReadOnlySet<int>> Holders = _ => new HashSet<int>();
        public Func<int, string?> Image = _ => null;
        public Func<IDictionary<string, string>> BaseEnv = () => new Dictionary<string, string>
        {
            ["PATH"] = @"C:\Windows",
            [SsgCli.InstallTokenEnv] = "secret-install",
            [SsgCli.AuthTokenEnv] = "secret-auth",
        };
        public bool LaunchFails;
        public bool SuperviseOk = true;
        private int _nextPid = 4000;

        public Rig() => Probe = spec =>
            Listening.Contains(spec.Name) ? new ChildProbe(true, true) : new ChildProbe(false, false);

        public ChildDaemonSupervisor Build() => new()
        {
            FindBinary = FindBinary,
            Launch = launch =>
            {
                Launches.Add(launch);
                if (LaunchFails) return new ChildLaunchResult(null, "spawn failed: access denied");
                var child = new FakeChild(_nextPid++);
                Children.Add(child);
                Listening.Add(launch.Label);
                return new ChildLaunchResult(child, null);
            },
            Supervise = pid =>
            {
                if (pid is { } p) Supervised.Add(p);
                return SuperviseOk;
            },
            Probe = (spec, _) => Task.FromResult(Probe(spec)),
            IsPortBindable = port => Task.FromResult(Bindable(port)),
            WaitReady = _ => Task.FromResult(Ready_()),
            OwnerProof = (pid, port) =>
            {
                OwnerChecks.Add((pid, port));
                return Task.FromResult(OwnerOk());
            },
            HoldersOf = Holders,
            ImagePathOf = Image,
            BaseEnv = BaseEnv,
            HomeDir = () => @"C:\Users\u\.sigmashake",
            Log = Logs.Add,
        };
    }

    private static ChildResult Of(IReadOnlyList<ChildResult> results, string name) =>
        results.Single(r => r.Name == name);

    [Fact]
    public void VitalsSpec_UsesTheC2Argv_OnTheLoopbackPortOnly()
    {
        var spec = ChildDaemonSpec.Vitals();
        Assert.Equal("vitals", spec.Name);
        Assert.Equal("sigmashake-vitals.exe", spec.ExeName);
        Assert.Equal(7914, spec.Port);
        Assert.Equal(new[] { "daemon", "--no-ui", "--listen", "127.0.0.1:7914" }, spec.Args);
        Assert.Empty(spec.Env);
        Assert.Equal(ChildIdentityKind.ServiceHeader, spec.Identity);
        Assert.Equal("sigmashake-vitals", spec.ServiceId);
    }

    [Fact]
    public void OpenrigSpec_UsesNoUi_TheLoopbackEnvAddress_AndAnAbsoluteLogFile()
    {
        var log = Path.Combine(Path.GetTempPath(), "openrigd.log");
        var spec = ChildDaemonSpec.Openrig(log);
        Assert.Equal("openrig", spec.Name);
        Assert.Equal("openrigd.exe", spec.ExeName);
        Assert.Equal(7957, spec.Port);
        Assert.Equal(new[] { "--no-ui", "--log-file", log }, spec.Args);
        Assert.Equal("127.0.0.1:7957", spec.Env["OPENRIG_ADDR"]);
        Assert.True(Path.IsPathRooted(spec.Args[2]));
        Assert.Equal(ChildIdentityKind.ServiceJson, spec.Identity);
        Assert.Equal("openrigd", spec.ServiceId);
    }

    [Fact]
    public void NoSpec_PassesATailnetOrWildcardBind_OrAServiceFlag()
    {
        foreach (var spec in new[] { ChildDaemonSpec.Vitals(), ChildDaemonSpec.Openrig(@"C:\x\openrigd.log") })
        {
            var all = string.Join(" ", spec.Args.Concat(spec.Env.Values)).ToLowerInvariant();
            Assert.DoesNotContain("tailnet", all);
            Assert.DoesNotContain("0.0.0.0", all);
            Assert.DoesNotContain("[::]", all);
            Assert.DoesNotContain("localhost", all);
            Assert.DoesNotContain("--bind", all);
            Assert.DoesNotContain("install", all);
        }
    }

    [Fact]
    public void DefaultSpecs_ListVitalsThenOpenrig_WithTheLogFileInTheHome()
    {
        var specs = ChildDaemonSpec.Defaults(@"C:\Users\u\.sigmashake");
        Assert.Equal(new[] { "vitals", "openrig" }, specs.Select(s => s.Name).ToArray());
        Assert.Equal(Path.Combine(@"C:\Users\u\.sigmashake", "openrigd.log"), specs[1].Args[2]);
    }

    [Fact]
    public async Task StartAll_WithoutServeHandles_StartsNothing()
    {
        var rig = new Rig();
        var results = await rig.Build().StartAllAsync(null);
        Assert.Empty(results);
        Assert.Empty(rig.Launches);
    }

    [Fact]
    public async Task Children_GetTheAddressOfTheProvenServe()
    {
        var rig = new Rig();
        await rig.Build().StartAllAsync(new DaemonHandles(null, null, 5601, false));
        Assert.Equal(2, rig.Launches.Count);
        Assert.All(rig.Launches, l => Assert.Equal("http://127.0.0.1:5601", l.Env["SSG_DASHBOARD_URL"]));
    }

    [Fact]
    public async Task Children_GetNoAddress_WhenThePortIsNotProven_AndAnInheritedValueIsDropped()
    {
        var rig = new Rig();
        rig.BaseEnv = () => new Dictionary<string, string>
        {
            ["PATH"] = @"C:\Windows",
            ["SSG_DASHBOARD_URL"] = "http://127.0.0.1:5599",
        };
        await rig.Build().StartAllAsync(new DaemonHandles(null, null, 0, false));
        Assert.Equal(2, rig.Launches.Count);
        Assert.All(rig.Launches, l => Assert.False(l.Env.ContainsKey("SSG_DASHBOARD_URL")));
    }

    [Fact]
    public async Task MissingBinary_IsASkip_WithAnActionableLine_AndNoLaunch()
    {
        var rig = new Rig { FindBinary = _ => null };
        var results = await rig.Build().StartAllAsync(Ready);
        Assert.All(results, r => Assert.Equal(ChildOutcome.SkippedNoBinary, r.Outcome));
        Assert.Equal(2, results.Count);
        Assert.Empty(rig.Launches);
        Assert.Contains(rig.Logs, l => l.Contains("sigmashake-vitals.exe") && l.Contains("not bundled"));
        Assert.Contains(rig.Logs, l => l.Contains("openrigd.exe") && l.Contains("not bundled"));
    }

    [Fact]
    public async Task OneMissingBinary_DoesNotStopTheOtherChild()
    {
        var rig = new Rig { FindBinary = name => name == "sigmashake-vitals.exe" ? null : @"C:\app\binaries\" + name };
        var results = await rig.Build().StartAllAsync(Ready);
        Assert.Equal(ChildOutcome.SkippedNoBinary, Of(results, "vitals").Outcome);
        Assert.Equal(ChildOutcome.Started, Of(results, "openrig").Outcome);
        Assert.Single(rig.Launches);
    }

    [Fact]
    public async Task FreePort_StartsBothChildren_WithTheC2Argv_InsideTheJobObject()
    {
        var rig = new Rig();
        var sup = rig.Build();
        var results = await sup.StartAllAsync(Ready);

        Assert.All(results, r => Assert.Equal(ChildOutcome.Started, r.Outcome));
        Assert.Equal(2, rig.Launches.Count);

        var vitals = rig.Launches.Single(l => l.Label == "vitals");
        Assert.Equal(@"C:\app\binaries\sigmashake-vitals.exe", vitals.Exe);
        Assert.Equal(new[] { "daemon", "--no-ui", "--listen", "127.0.0.1:7914" }, vitals.Args);
        Assert.Equal(@"C:\Users\u\.sigmashake", vitals.Cwd);

        var openrig = rig.Launches.Single(l => l.Label == "openrig");
        Assert.Equal(@"C:\app\binaries\openrigd.exe", openrig.Exe);
        Assert.Equal("--no-ui", openrig.Args[0]);
        Assert.Equal("--log-file", openrig.Args[1]);
        Assert.Equal(Path.Combine(@"C:\Users\u\.sigmashake", "openrigd.log"), openrig.Args[2]);
        Assert.Equal("127.0.0.1:7957", openrig.Env["OPENRIG_ADDR"]);

        Assert.Equal(rig.Children.Select(c => c.Id).OrderBy(i => i), rig.Supervised.OrderBy(i => i));
        Assert.Contains((rig.Children[0].Id, 7914), rig.OwnerChecks);
        Assert.Contains((rig.Children[1].Id, 7957), rig.OwnerChecks);
        Assert.Equal(2, sup.OwnedCount);
    }

    [Fact]
    public async Task TheChildEnvironment_DropsTheSignInTokens_AndKeepsTheRest()
    {
        var rig = new Rig();
        await rig.Build().StartAllAsync(Ready);
        foreach (var launch in rig.Launches)
        {
            Assert.False(launch.Env.ContainsKey(SsgCli.InstallTokenEnv));
            Assert.False(launch.Env.ContainsKey(SsgCli.AuthTokenEnv));
            Assert.Equal(@"C:\Windows", launch.Env["PATH"]);
        }
    }

    [Fact]
    public async Task OpenrigEnv_OverridesAnInheritedAddress()
    {
        var rig = new Rig
        {
            BaseEnv = () => new Dictionary<string, string> { ["OPENRIG_ADDR"] = "0.0.0.0:9999" },
        };
        await rig.Build().StartAllAsync(Ready);
        var openrig = rig.Launches.Single(l => l.Label == "openrig");
        Assert.Equal("127.0.0.1:7957", openrig.Env["OPENRIG_ADDR"]);
        var vitals = rig.Launches.Single(l => l.Label == "vitals");
        Assert.Equal("0.0.0.0:9999", vitals.Env["OPENRIG_ADDR"]);
    }

    [Fact]
    public async Task AJobObjectFailure_IsLogged_AndTheChildStillStops_AtStopAll()
    {
        var rig = new Rig { SuperviseOk = false };
        var sup = rig.Build();
        var results = await sup.StartAllAsync(Ready);
        Assert.All(results, r => Assert.Equal(ChildOutcome.Started, r.Outcome));
        Assert.Contains(rig.Logs, l => l.Contains("not assigned to the Windows Job Object"));
        sup.StopAll();
        Assert.All(rig.Children, c => Assert.Equal(1, c.Kills));
    }

    [Fact]
    public async Task StopAll_EndsEveryOwnedChild_Once_AndASecondCallIsANoOp()
    {
        var rig = new Rig();
        var sup = rig.Build();
        await sup.StartAllAsync(Ready);
        sup.StopAll();
        sup.StopAll();
        Assert.Equal(0, sup.OwnedCount);
        Assert.All(rig.Children, c => Assert.Equal(1, c.Kills));
    }

    [Fact]
    public async Task StartAll_AgainWhileTheChildrenRun_IsAlreadyRunning_AndLaunchesNothing()
    {
        var rig = new Rig();
        var sup = rig.Build();
        await sup.StartAllAsync(Ready);
        var second = await sup.StartAllAsync(Ready);
        Assert.All(second, r => Assert.Equal(ChildOutcome.AlreadyRunning, r.Outcome));
        Assert.Equal(2, rig.Launches.Count);
    }

    [Fact]
    public async Task StartAll_AfterAChildDied_LaunchesItAgain()
    {
        var rig = new Rig();
        var sup = rig.Build();
        await sup.StartAllAsync(Ready);
        rig.Children[0].HasExited = true;
        rig.Listening.Remove("vitals");
        var second = await sup.StartAllAsync(Ready);
        Assert.Equal(ChildOutcome.Started, Of(second, "vitals").Outcome);
        Assert.Equal(ChildOutcome.AlreadyRunning, Of(second, "openrig").Outcome);
        Assert.Equal(3, rig.Launches.Count);
    }

    [Fact]
    public async Task BusyPort_WithTheSameDaemon_IsAdopted_NotOwned_AndNeverKilled()
    {
        var rig = new Rig
        {
            Probe = _ => new ChildProbe(true, true),
            Holders = _ => new HashSet<int> { 777 },
            Image = pid => pid == 777 ? @"C:\x\binaries\SIGMASHAKE-VITALS.EXE" : null,
        };
        var sup = rig.Build();
        var results = await sup.StartAllAsync(Ready);

        Assert.Equal(ChildOutcome.Adopted, Of(results, "vitals").Outcome);
        Assert.Equal(ChildOutcome.SkippedPortBusy, Of(results, "openrig").Outcome);
        Assert.Empty(rig.Launches);
        Assert.Equal(0, sup.OwnedCount);
        sup.StopAll();
        Assert.Contains(rig.Logs, l => l.Contains("adopted") && l.Contains("7914"));
    }

    [Fact]
    public async Task BusyPort_WithAForeignAnswer_IsSkipped_WithTheNextStep()
    {
        var rig = new Rig { Probe = _ => new ChildProbe(true, false) };
        var results = await rig.Build().StartAllAsync(Ready);
        Assert.All(results, r => Assert.Equal(ChildOutcome.SkippedPortBusy, r.Outcome));
        Assert.Empty(rig.Launches);
        Assert.Contains(rig.Logs, l => l.Contains("7914") && l.Contains("another program") && l.Contains("netstat"));
    }

    [Fact]
    public async Task BusyPort_WithTheRightAnswer_ButAnUnreadableHolder_IsNotAdopted()
    {
        var rig = new Rig
        {
            Probe = _ => new ChildProbe(true, true),
            Holders = _ => new HashSet<int>(),
            Image = _ => null,
        };
        var results = await rig.Build().StartAllAsync(Ready);
        Assert.All(results, r => Assert.Equal(ChildOutcome.SkippedPortBusy, r.Outcome));
        Assert.Empty(rig.Launches);
    }

    [Fact]
    public async Task BusyPort_WithTheRightAnswer_ButAWrongImageName_IsNotAdopted()
    {
        var rig = new Rig
        {
            Probe = _ => new ChildProbe(true, true),
            Holders = _ => new HashSet<int> { 5 },
            Image = _ => @"C:\Windows\System32\notepad.exe",
        };
        var results = await rig.Build().StartAllAsync(Ready);
        Assert.All(results, r => Assert.Equal(ChildOutcome.SkippedPortBusy, r.Outcome));
    }

    [Fact]
    public async Task SilentButUnbindablePort_IsSkipped_AndNothingStarts()
    {
        var rig = new Rig { Bindable = _ => false };
        var results = await rig.Build().StartAllAsync(Ready);
        Assert.All(results, r => Assert.Equal(ChildOutcome.SkippedPortBusy, r.Outcome));
        Assert.Empty(rig.Launches);
    }

    [Fact]
    public async Task ASpawnFailure_IsASkip_WithTheReason()
    {
        var rig = new Rig { LaunchFails = true };
        var results = await rig.Build().StartAllAsync(Ready);
        Assert.All(results, r => Assert.Equal(ChildOutcome.SkippedSpawnFailed, r.Outcome));
        Assert.Contains(rig.Logs, l => l.Contains("access denied"));
    }

    [Fact]
    public async Task ANotReadyChild_IsEnded_AndSkipped()
    {
        var rig = new Rig { Ready_ = () => false };
        var sup = rig.Build();
        var results = await sup.StartAllAsync(Ready);
        Assert.All(results, r => Assert.Equal(ChildOutcome.SkippedNotReady, r.Outcome));
        Assert.All(rig.Children, c => Assert.Equal(1, c.Kills));
        Assert.Equal(0, sup.OwnedCount);
    }

    [Fact]
    public async Task AChildThatExitedBeforeItBound_IsReportedWithItsExitCode()
    {
        var rig = new Rig { Ready_ = () => false };
        var sup = rig.Build();
        sup.AfterLaunch = child => { if (child is FakeChild f) { f.HasExited = true; f.ExitCode = 1; } };
        var results = await sup.StartAllAsync(Ready);
        Assert.All(results, r => Assert.Equal(ChildOutcome.SkippedNotReady, r.Outcome));
        Assert.Contains(rig.Logs, l => l.Contains("exited") && l.Contains("code 1"));
    }

    [Fact]
    public async Task AForeignHolderOfTheChildPort_EndsTheChild_AndSkips()
    {
        var rig = new Rig { OwnerOk = () => false };
        var sup = rig.Build();
        var results = await sup.StartAllAsync(Ready);
        Assert.All(results, r => Assert.Equal(ChildOutcome.SkippedForeignHolder, r.Outcome));
        Assert.All(rig.Children, c => Assert.Equal(1, c.Kills));
        Assert.Equal(0, sup.OwnedCount);
    }

    [Fact]
    public async Task AChildThatAnswersAsTheWrongDaemon_AfterTheStart_IsEnded()
    {
        var rig = new Rig();
        var seen = new HashSet<string>();
        rig.Probe = spec => seen.Add(spec.Name) ? new ChildProbe(false, false) : new ChildProbe(true, false);
        var results = await rig.Build().StartAllAsync(Ready);
        Assert.All(results, r => Assert.Equal(ChildOutcome.SkippedForeignHolder, r.Outcome));
        Assert.All(rig.Children, c => Assert.Equal(1, c.Kills));
    }

    [Fact]
    public async Task AnExceptionInOneChild_IsContained_AndTheOtherStillStarts()
    {
        var rig = new Rig();
        var sup = rig.Build();
        var first = true;
        var inner = sup.Probe;
        sup.Probe = (spec, ms) =>
        {
            if (first) { first = false; throw new InvalidOperationException("boom"); }
            return inner(spec, ms);
        };
        var results = await sup.StartAllAsync(Ready);
        Assert.Equal(ChildOutcome.Failed, results[0].Outcome);
        Assert.Equal(ChildOutcome.Started, results[1].Outcome);
        Assert.Contains(rig.Logs, l => l.Contains("boom"));
    }

    [Theory]
    [InlineData(200, "sigmashake-vitals", "ok", true)]
    [InlineData(503, "sigmashake-vitals", "degraded", true)]
    [InlineData(200, "other", "ok", false)]
    [InlineData(200, null, "ok", false)]
    public void IdentityMatches_ForTheVitalsHeader(int status, string? header, string body, bool expected)
    {
        var spec = ChildDaemonSpec.Vitals();
        Assert.Equal(expected, ChildDaemonSupervisor.IdentityMatches(spec, status, header, body));
    }

    [Theory]
    [InlineData(200, "{\"service\":\"openrigd\",\"ok\":true}", true)]
    [InlineData(200, "{\"ok\":true}", false)]
    [InlineData(200, "{\"service\":\"openrigd\"}", false)]
    [InlineData(200, "{\"service\":\"openrigd\",\"ok\":false}", false)]
    [InlineData(200, "{\"service\":\"other\",\"ok\":true}", false)]
    [InlineData(200, "not json", false)]
    [InlineData(200, "[1,2]", false)]
    [InlineData(500, "{\"service\":\"openrigd\",\"ok\":true}", false)]
    public void IdentityMatches_ForTheOpenrigJson(int status, string body, bool expected)
    {
        var spec = ChildDaemonSpec.Openrig(@"C:\x\openrigd.log");
        Assert.Equal(expected, ChildDaemonSupervisor.IdentityMatches(spec, status, null, body));
    }

    private static async Task<(TcpListener listener, Task server)> Serve(string response)
    {
        var listener = new TcpListener(IPAddress.Loopback, 0);
        listener.Start();
        var server = Task.Run(async () =>
        {
            try
            {
                using var client = await listener.AcceptTcpClientAsync();
                var stream = client.GetStream();
                var buf = new byte[2048];
                _ = await stream.ReadAsync(buf);
                var bytes = Encoding.ASCII.GetBytes(response);
                await stream.WriteAsync(bytes);
                await stream.FlushAsync();
            }
            catch
            {
            }
        });
        await Task.Yield();
        return (listener, server);
    }

    [Fact]
    public async Task ProbeAsync_ReadsTheVitalsHeader_FromALoopbackServer()
    {
        var (listener, server) = await Serve(
            "HTTP/1.1 200 OK\r\nX-Sigmashake-Service: sigmashake-vitals\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok");
        try
        {
            var port = ((IPEndPoint)listener.LocalEndpoint).Port;
            var probe = await ChildDaemonSupervisor.ProbeAsync(ChildDaemonSpec.Vitals() with { Port = port }, 2000);
            Assert.True(probe.Reachable);
            Assert.True(probe.IsSameDaemon);
        }
        finally
        {
            listener.Stop();
            await server;
        }
    }

    [Fact]
    public async Task ProbeAsync_ReadsTheOpenrigJson_FromALoopbackServer()
    {
        const string body = "{\"service\":\"openrigd\",\"ok\":true}";
        var (listener, server) = await Serve(
            "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: " + body.Length + "\r\nConnection: close\r\n\r\n" + body);
        try
        {
            var port = ((IPEndPoint)listener.LocalEndpoint).Port;
            var spec = ChildDaemonSpec.Openrig(@"C:\x\openrigd.log") with { Port = port };
            var probe = await ChildDaemonSupervisor.ProbeAsync(spec, 2000);
            Assert.True(probe.Reachable);
            Assert.True(probe.IsSameDaemon);
        }
        finally
        {
            listener.Stop();
            await server;
        }
    }

    [Fact]
    public async Task ProbeAsync_ForAnotherServer_IsReachableButNotTheSameDaemon()
    {
        var (listener, server) = await Serve(
            "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nhi");
        try
        {
            var port = ((IPEndPoint)listener.LocalEndpoint).Port;
            var probe = await ChildDaemonSupervisor.ProbeAsync(ChildDaemonSpec.Vitals() with { Port = port }, 2000);
            Assert.True(probe.Reachable);
            Assert.False(probe.IsSameDaemon);
        }
        finally
        {
            listener.Stop();
            await server;
        }
    }

    [Fact]
    public async Task ProbeAsync_ForAClosedPort_IsNotReachable()
    {
        var l = new TcpListener(IPAddress.Loopback, 0);
        l.Start();
        var port = ((IPEndPoint)l.LocalEndpoint).Port;
        l.Stop();
        var probe = await ChildDaemonSupervisor.ProbeAsync(ChildDaemonSpec.Vitals() with { Port = port }, 500);
        Assert.False(probe.Reachable);
        Assert.False(probe.IsSameDaemon);
    }

    [Fact]
    public void BundledBinary_IsFoundBesideTheApp_AndAMissingOneIsNull()
    {
        var root = TestEnv.NewTempDir("child-bin");
        try
        {
            Directory.CreateDirectory(Path.Combine(root, "binaries"));
            File.WriteAllText(Path.Combine(root, "binaries", "openrigd.exe"), "x");
            Assert.Equal(Path.Combine(root, "binaries", "openrigd.exe"), ChildDaemonSupervisor.BundledBinary(root, "openrigd.exe"));
            Assert.Null(ChildDaemonSupervisor.BundledBinary(root, "sigmashake-vitals.exe"));
        }
        finally
        {
            TestEnv.TryDeleteDir(root);
        }
    }

    [Fact]
    public void TheDefaultLaunch_OfAMissingFile_ReturnsAnErrorText_AndDoesNotThrow()
    {
        var missing = Path.Combine(TestEnv.NewTempDir("child-launch"), "nope.exe");
        var result = ChildDaemonSupervisor.DefaultLaunch(
            new ChildLaunch(missing, new[] { "--no-ui" }, new Dictionary<string, string>(), null, "vitals"));
        Assert.Null(result.Child);
        Assert.False(string.IsNullOrEmpty(result.Error));
    }

    [Fact]
    public void ProcessChild_WrapsAnExitedState_Safely()
    {
        var child = new ProcessChild(null);
        Assert.True(child.HasExited);
        Assert.Null(child.ExitCode);
        child.Kill();
    }
}
