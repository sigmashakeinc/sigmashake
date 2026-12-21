using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Linq;
using System.Threading;
using System.Threading.Tasks;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using Xunit;
using FakeServe = SigmaShake.Desktop.Tests.F293ServeOwnershipReproTests.FakeServe;

namespace SigmaShake.Desktop.Tests;

[Collection("DaemonPorts")]
public sealed class F293AdoptProofTests
{
    private const long Start = 1_780_000_000_000;
    private const int FakePid = 4242;
    private const string ServeCmdline = "\"C:\\Program Files\\SigmaShake\\ssg.exe\" serve --port 5599";
    private const string LiveJson = "{\"version\":\"9.9.9\",\"pid\":4242}";
    private const string SsgFile = "C:\\Program Files\\SigmaShake\\binaries\\ssg.exe";

    private sealed class Scope : IDisposable
    {
        private readonly Func<int?, int, string?, string?> _adopt = ServeProof.AdoptRefusalOf;
        private readonly Func<int, string?> _img = ServeProof.ImagePathOf;
        private readonly Func<string, string?> _sig = ServeProof.SignatureRefusalOf;
        private readonly Func<int, IReadOnlySet<int>> _l = ServeProof.ListenersOf;
        private readonly Func<int, string?> _c = ServeProof.CmdlineOf;
        private readonly Func<int, long?> _s = ServeProof.StartMsOf;
        private readonly Func<bool, string?> _raw = OwnedProcessRecord.ReadRaw;
        private readonly Func<int, DateTime?> _st = OwnedProcessRecord.StartTimeOf;

        public Scope(
            IEnumerable<int>? owners = null,
            Func<int, string?>? cmdline = null,
            Func<int, long?>? startMs = null,
            string? record = null,
            Func<int, DateTime?>? recordStartOf = null,
            Func<int, string?>? image = null,
            Func<string, string?>? signature = null)
        {
            var set = new HashSet<int>(owners ?? Array.Empty<int>());
            ServeProof.AdoptRefusalOf = ServeProof.AdoptRefusal;
            ServeProof.ImagePathOf = image ?? (_ => SsgFile);
            ServeProof.SignatureRefusalOf = signature ?? (_ => null);
            ServeProof.ListenersOf = _ => set;
            ServeProof.CmdlineOf = cmdline ?? (_ => ServeCmdline);
            ServeProof.StartMsOf = startMs ?? (_ => Start);
            OwnedProcessRecord.ReadRaw = _ => record;
            OwnedProcessRecord.StartTimeOf = recordStartOf ?? (_ => DateTimeOffset.FromUnixTimeMilliseconds(Start).UtcDateTime);
        }

        public void Dispose()
        {
            ServeProof.AdoptRefusalOf = _adopt;
            ServeProof.ImagePathOf = _img;
            ServeProof.SignatureRefusalOf = _sig;
            ServeProof.ListenersOf = _l;
            ServeProof.CmdlineOf = _c;
            ServeProof.StartMsOf = _s;
            OwnedProcessRecord.ReadRaw = _raw;
            OwnedProcessRecord.StartTimeOf = _st;
        }
    }

    private static async Task<DaemonManager.ScanResult> ScanReachedAsync(
        FakeServe fake, string bundled, long bundledUnix = 0, string? ssgPath = null)
    {
        var clock = Stopwatch.StartNew();
        while (true)
        {
            var r = await DaemonManager.ScanPortsAsync(bundled, new[] { fake.Port }, bundledUnix, false, ssgPath);
            if (Volatile.Read(ref fake.HealthHits) > 0 || r.AdoptPort is not null) return r;
            if (clock.Elapsed > TimeSpan.FromSeconds(3)) return r;
            await Task.Delay(50);
        }
    }

    [Fact]
    public async Task F293_FakeListenerThatAnswersTheHealthShape_IsNotAdopted_AndSeesNoToken()
    {
        var tracked = new List<Process>();
        var child = F293ServeOwnershipReproTests.StartLiveChild(tracked);
        using var fake = new FakeServe(
            "{\"version\":\"9.9.9\",\"pid\":" + child.Id.ToString(CultureInfo.InvariantCulture) + "}");
        int freePort = F293ServeOwnershipReproTests.GetEphemeralLoopbackPort();
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("f293-adopt-repro");
                File.WriteAllText(home.Path("dashboard.token"), "{\"token\":\"abc123-f293\"}");
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                env.Set("SSG_DAEMON_PID", Path.Combine(home.HomeDir, "evald.pid"));
                env.Set("SSG_DAEMON_SOCKET", Path.Combine(home.HomeDir, "evald.sock"));
                var saved = ServeProof.AdoptRefusalOf;
                var savedListeners = ServeProof.ListenersOf;
                ServeProof.AdoptRefusalOf = ServeProof.AdoptRefusal;
                ServeProof.ListenersOf = ServeProof.ListeningPids;
                try
                {
                    var mgr = new DaemonManager
                    {
                        BundledVersionProbe = _ => "9.9.9",
                        ScanPorts = v => ScanReachedAsync(fake, v!),
                        SpawnProcess = (exe, args, e, cwd, label) =>
                            new SpawnResult(true, F293ServeOwnershipReproTests.StartExitedChild(tracked), null),
                        SuperviseChild = _ => true,
                        FindFreePort = () => Task.FromResult<int?>(freePort),
                        WaitForPort = _ => Task.FromResult(true),
                    };
                    var handles = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());
                    Assert.False(handles.Adopted, "a listener that only answers the health shape was adopted");
                    Assert.Equal(freePort, handles.DashboardPort);
                }
                finally
                {
                    ServeProof.AdoptRefusalOf = saved;
                    ServeProof.ListenersOf = savedListeners;
                }
            }

            Assert.False(child.WaitForExit(300));
            Assert.NotEmpty(fake.AuthHeaders);
            Assert.DoesNotContain(fake.AuthHeaders, h => h is not null);
        }
        finally { F293ServeOwnershipReproTests.CleanUp(tracked); }
    }

    private static async Task AssertNotAdoptedAsync(
        string json, Func<Scope> scope, string bundled = "9.9.9", long bundledUnix = 0, string? ssgPath = null)
    {
        using var fake = new FakeServe(json);
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("f293-adopt-refuse");
            File.WriteAllText(home.Path("dashboard.token"), "{\"token\":\"abc123-f293\"}");
            using var s = scope();
            var r = await ScanReachedAsync(fake, bundled, bundledUnix, ssgPath);
            Assert.True(Volatile.Read(ref fake.HealthHits) > 0, "the scan did not reach the fake");
            Assert.Null(r.AdoptPort);
            Assert.False(r.DowngradeRefused);
            Assert.Empty(r.StaleServePids);
        }
        Assert.DoesNotContain(fake.AuthHeaders, h => h is not null);
    }

    [Fact]
    public Task F293_Refused_PidNotReported() =>
        AssertNotAdoptedAsync("{\"version\":\"9.9.9\"}", () => new Scope(owners: new[] { FakePid }));

    [Fact]
    public Task F293_Refused_PidDoesNotOwnTheListeningSocket() =>
        AssertNotAdoptedAsync(LiveJson, () => new Scope(owners: new[] { 1111 }));

    [Fact]
    public Task F293_Refused_NoListenerOwner() =>
        AssertNotAdoptedAsync(LiveJson, () => new Scope());

    [Theory]
    [InlineData(null)]
    [InlineData("C:\\Windows\\System32\\cmd.exe /c ping 127.0.0.1")]
    [InlineData("C:\\tools\\ssg.exe daemon")]
    public Task F293_Refused_CmdlineIsNotAnSsgServe(string? cmdline) =>
        AssertNotAdoptedAsync(LiveJson, () => new Scope(owners: new[] { FakePid }, cmdline: _ => cmdline));

    [Fact]
    public Task F293_Refused_StartTimeNotReadable() =>
        AssertNotAdoptedAsync(LiveJson, () => new Scope(owners: new[] { FakePid }, startMs: _ => null));

    [Fact]
    public Task F293_Refused_StartTimeChangesDuringTheProof()
    {
        var calls = 0;
        return AssertNotAdoptedAsync(
            LiveJson,
            () => new Scope(owners: new[] { FakePid }, startMs: _ => (Interlocked.Increment(ref calls) % 2) == 1 ? Start : Start + 60_000));
    }

    [Fact]
    public Task F293_Refused_RecordNamesThePidButTheStartTimeDiffers() =>
        AssertNotAdoptedAsync(
            LiveJson,
            () => new Scope(
                owners: new[] { FakePid },
                record: $"{FakePid}:{Start}",
                recordStartOf: _ => DateTimeOffset.FromUnixTimeMilliseconds(Start + 3_600_000).UtcDateTime));

    [Fact]
    public Task F293_Refused_DowngradeGuardAdopt_IsProofGatedToo() =>
        AssertNotAdoptedAsync(
            "{\"version\":\"1.1.9-dev\",\"pid\":4242,\"commitUnix\":1781000000}",
            () => new Scope(owners: new[] { 1111 }),
            bundled: "0.0.0-dev",
            bundledUnix: 1_780_990_000);

    private static async Task<DaemonManager.ScanResult> ScanAdoptedAsync(
        string json, Func<Scope> scope, string bundled = "9.9.9", long bundledUnix = 0, string? ssgPath = null)
    {
        using var fake = new FakeServe(json);
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("f293-adopt-ok");
            using var s = scope();
            var r = await ScanReachedAsync(fake, bundled, bundledUnix, ssgPath);
            Assert.Equal(fake.Port, r.AdoptPort);
            return r;
        }
    }

    [Fact]
    public async Task F293_Adopted_WhenAllFactsHold_NoRecord() =>
        await ScanAdoptedAsync(LiveJson, () => new Scope(owners: new[] { FakePid }));

    [Fact]
    public async Task F293_Adopted_WhenTheRecordAgrees() =>
        await ScanAdoptedAsync(LiveJson, () => new Scope(owners: new[] { FakePid }, record: $"{FakePid}:{Start}"));

    [Fact]
    public async Task F293_Adopted_WhenTheRecordNamesAnotherPid() =>
        await ScanAdoptedAsync(LiveJson, () => new Scope(owners: new[] { FakePid }, record: "7:1"));

    [Fact]
    public async Task F293_Adopted_DowngradeGuard_WhenAllFactsHold()
    {
        var r = await ScanAdoptedAsync(
            "{\"version\":\"1.1.9-dev\",\"pid\":4242,\"commitUnix\":1781000000}",
            () => new Scope(owners: new[] { FakePid }),
            bundled: "0.0.0-dev",
            bundledUnix: 1_780_990_000);
        Assert.True(r.DowngradeRefused);
    }

    [Fact]
    public Task F293_Refused_ImageIsAnotherSsgFile() =>
        AssertNotAdoptedAsync(
            LiveJson,
            () => new Scope(owners: new[] { FakePid }, image: _ => "C:\\Users\\u\\.sigmashake\\bin\\ssg.exe"),
            ssgPath: SsgFile);

    [Fact]
    public Task F293_Refused_ImagePathNotReadable() =>
        AssertNotAdoptedAsync(
            LiveJson, () => new Scope(owners: new[] { FakePid }, image: _ => null), ssgPath: SsgFile);

    [Fact]
    public Task F293_Refused_SignatureGateRefusesTheImage() =>
        AssertNotAdoptedAsync(
            LiveJson,
            () => new Scope(owners: new[] { FakePid }, signature: _ => "the bundled ssg binary has no valid signature"),
            ssgPath: SsgFile);

    [Fact]
    public async Task F293_Adopted_WhenTheImageIsTheSsgFile_AndTheSignatureGatePasses()
    {
        var gated = new List<string>();
        await ScanAdoptedAsync(
            LiveJson,
            () => new Scope(
                owners: new[] { FakePid },
                image: _ => SsgFile.ToUpperInvariant(),
                signature: p => { gated.Add(p); return null; }),
            ssgPath: SsgFile);
        Assert.NotEmpty(gated);
    }

    [Fact]
    public void F293_SamePath_Table()
    {
        Assert.True(ServeProof.SamePath("C:\\a\\ssg.exe", "c:\\A\\..\\a\\SSG.EXE"));
        Assert.False(ServeProof.SamePath("C:\\a\\ssg.exe", "C:\\b\\ssg.exe"));
        Assert.False(ServeProof.SamePath("C:\\a\\ssg.exe", "bad\0path"));
    }

    [Fact]
    public void F293_SamePath_ResolvesAJunction_AndAShortName()
    {
        var root = TestEnv.NewTempDir("f293-samepath");
        var link = Path.Combine(root, "link");
        try
        {
            var real = Path.Combine(root, "real folder with a long name");
            Directory.CreateDirectory(real);
            var file = Path.Combine(real, "ssg.exe");
            File.WriteAllText(file, "x");
            File.WriteAllText(Path.Combine(real, "other.exe"), "y");

            var psi = new ProcessStartInfo("cmd.exe", $"/c mklink /J \"{link}\" \"{real}\"")
            {
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardOutput = true,
                RedirectStandardError = true,
            };
            using (var p = Process.Start(psi)!)
            {
                p.StandardOutput.ReadToEnd();
                p.StandardError.ReadToEnd();
                Assert.True(p.WaitForExit(4_000));
                Assert.Equal(0, p.ExitCode);
            }

            var viaLink = Path.Combine(link, "ssg.exe");
            Assert.True(ServeProof.SamePath(viaLink, file));
            Assert.True(ServeProof.SamePath(file, viaLink));
            Assert.False(ServeProof.SamePath(Path.Combine(link, "other.exe"), file));
            Assert.Equal(ServeProof.FinalPath(file), ServeProof.FinalPath(viaLink));

            var shortDir = GetShortPath(real);
            Assert.True(ServeProof.SamePath(Path.Combine(shortDir, "ssg.exe"), file));
        }
        finally
        {
            try { Directory.Delete(link); } catch { }
            TestEnv.TryDeleteDir(root);
        }
    }

    [System.Runtime.InteropServices.DllImport("kernel32.dll", CharSet = System.Runtime.InteropServices.CharSet.Unicode)]
    private static extern uint GetShortPathNameW(string longPath, System.Text.StringBuilder shortPath, uint length);

    private static string GetShortPath(string path)
    {
        var sb = new System.Text.StringBuilder(520);
        var n = GetShortPathNameW(path, sb, (uint)sb.Capacity);
        return n == 0 || n > sb.Capacity ? path : sb.ToString();
    }

    [Fact]
    public void F293_FinalPath_OfAMissingFile_IsItsFullPath()
    {
        Assert.Equal(Path.GetFullPath("C:\\nope\\..\\a\\ssg.exe"), ServeProof.FinalPath("C:\\nope\\..\\a\\ssg.exe"));
    }

    [Fact]
    public void F293_QueryImagePath_ReadsThisProcess_AndNullForAnUnusedPid()
    {
        var image = ServeProof.QueryImagePath(Environment.ProcessId);
        Assert.NotNull(image);
        Assert.True(ServeProof.SamePath(image!, Environment.ProcessPath!));
        Assert.Null(ServeProof.QueryImagePath(0));
        Assert.Null(ServeProof.QueryImagePath(int.MaxValue - 1));
    }

    [Fact]
    public void F293_ShippedDefaults_AreTheRealProofs()
    {
        Assert.Equal(
            ((Func<int?, int, string?, string?>)ServeProof.AdoptRefusal).Method,
            TestAssemblyInit.ShippedAdoptRefusalOf!.Method);
        Assert.Equal(
            ((Func<int, int, Task<bool>>)ServeProof.SpawnedServeOwnsPortAsync).Method,
            TestAssemblyInit.ShippedSpawnOwnerProofOf!.Method);
        Assert.Equal(
            ((Func<int, IReadOnlySet<int>>)ServeProof.ListeningPids).Method,
            TestAssemblyInit.ShippedListenersOf!.Method);
    }

    [Fact]
    public void F293_AdoptRefusal_UnknownPid_Refused()
    {
        using var scope = new Scope(owners: new[] { FakePid });
        Assert.NotNull(ServeProof.AdoptRefusal(null, 5599));
        Assert.Null(ServeProof.AdoptRefusal(FakePid, 5599));
    }

    [Theory]
    [InlineData(null, false)]
    [InlineData("", false)]
    [InlineData("garbage", false)]
    [InlineData("4242:x", false)]
    [InlineData("1:2:3", false)]
    [InlineData("7:1780000000000", false)]
    [InlineData("4242:1780000000000", false)]
    [InlineData("4242:1", true)]
    public void F293_Contradicts_Table(string? record, bool expected)
    {
        using var scope = new Scope(record: record);
        Assert.Equal(expected, OwnedProcessRecord.Contradicts(OwnedProcessRecord.Serve, FakePid));
    }

    [Fact]
    public void F293_Contradicts_RecordNamesThePid_StartUnreadable_IsTrue()
    {
        using var scope = new Scope(record: $"{FakePid}:{Start}", recordStartOf: _ => null);
        Assert.True(OwnedProcessRecord.Contradicts(OwnedProcessRecord.Serve, FakePid));
    }

    [Fact]
    public void F293_Contradicts_ReadFails_IsFalse()
    {
        using var scope = new Scope();
        var saved = OwnedProcessRecord.ReadRaw;
        OwnedProcessRecord.ReadRaw = _ => throw new InvalidOperationException("registry");
        try { Assert.False(OwnedProcessRecord.Contradicts(OwnedProcessRecord.Serve, FakePid)); }
        finally { OwnedProcessRecord.ReadRaw = saved; }
    }
}
