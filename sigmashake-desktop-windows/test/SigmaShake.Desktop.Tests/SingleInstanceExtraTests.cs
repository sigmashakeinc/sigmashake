using System;
using System.Diagnostics;
using System.IO;
using System.IO.Pipes;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Integration;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class SingleInstanceExtraTests
{
    private const string LockFile = "desktop.lock";

    private static int DeadOwnerPid() => 0x6FFF_FFFF;

    [Fact]
    public void Acquire_OnFreshHome_ReturnsTrue_AndWritesLockWithCurrentPid()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("si-acquire-fresh");
            try
            {
                Assert.True(SingleInstance.Acquire());

                var path = home.Path(LockFile);
                Assert.True(File.Exists(path));
                Assert.Equal(
                    Environment.ProcessId.ToString(System.Globalization.CultureInfo.InvariantCulture),
                    File.ReadAllText(path).Trim());
            }
            finally
            {
                SingleInstance.Release();
            }
        }
    }

    [Fact]
    public void Acquire_CreatesSigmashakeHomeDirectory_WhenMissing()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("si-acquire-mkdir");
            TestEnv.TryDeleteDir(home.HomeDir);
            Assert.False(Directory.Exists(home.HomeDir));
            try
            {
                Assert.True(SingleInstance.Acquire());
                Assert.True(Directory.Exists(home.HomeDir));
                Assert.True(File.Exists(home.Path(LockFile)));
            }
            finally
            {
                SingleInstance.Release();
            }
        }
    }

    [Fact]
    public void Acquire_TwiceFromSameProcess_BothReturnTrue_OwnerIsSelf()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("si-acquire-twice");
            try
            {
                Assert.True(SingleInstance.Acquire());
                Assert.True(SingleInstance.Acquire());

                Assert.Equal(
                    Environment.ProcessId.ToString(System.Globalization.CultureInfo.InvariantCulture),
                    File.ReadAllText(home.Path(LockFile)).Trim());
            }
            finally
            {
                SingleInstance.Release();
            }
        }
    }

    [Fact]
    public void Acquire_WhenLockIsEmpty_ReturnsFalse_AndLeavesLockIntact()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("si-acquire-empty");
            var path = home.Path(LockFile);
            File.WriteAllText(path, string.Empty);

            Assert.False(SingleInstance.Acquire());
            Assert.True(File.Exists(path));
            Assert.Equal(string.Empty, File.ReadAllText(path));
        }
    }

    [Fact]
    public void Acquire_WhenLockIsWhitespace_ReturnsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("si-acquire-ws");
            var path = home.Path(LockFile);
            File.WriteAllText(path, "   \r\n  ");

            Assert.False(SingleInstance.Acquire());
            Assert.True(File.Exists(path));
        }
    }

    [Fact]
    public void Acquire_WhenLockIsNonNumericGarbage_ReturnsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("si-acquire-garbage");
            var path = home.Path(LockFile);
            File.WriteAllText(path, "not-a-pid");

            Assert.False(SingleInstance.Acquire());
            Assert.True(File.Exists(path));
        }
    }

    [Fact]
    public void Acquire_WhenLockOwnerIsNegative_ReturnsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("si-acquire-negpid");
            var path = home.Path(LockFile);
            File.WriteAllText(path, "-5");

            Assert.False(SingleInstance.Acquire());
            Assert.True(File.Exists(path));
        }
    }

    [Fact]
    public void Acquire_WhenLockOwnerIsZero_ReturnsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("si-acquire-zeropid");
            var path = home.Path(LockFile);
            File.WriteAllText(path, "0");

            Assert.False(SingleInstance.Acquire());
            Assert.True(File.Exists(path));
        }
    }

    [Fact]
    public void Acquire_WhenLockOwnerIsDeadPid_ReclaimsAndReturnsTrue()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("si-acquire-stale");
            var path = home.Path(LockFile);
            int deadPid = DeadOwnerPid();
            File.WriteAllText(path, deadPid.ToString(System.Globalization.CultureInfo.InvariantCulture));
            try
            {
                Assert.True(SingleInstance.Acquire());
                Assert.Equal(
                    Environment.ProcessId.ToString(System.Globalization.CultureInfo.InvariantCulture),
                    File.ReadAllText(path).Trim());
            }
            finally
            {
                SingleInstance.Release();
            }
        }
    }

    [Fact]
    public void Acquire_AfterReclaim_LockIsReleasableBySelf()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("si-acquire-stale-release");
            var path = home.Path(LockFile);
            int deadPid = DeadOwnerPid();
            File.WriteAllText(path, deadPid.ToString(System.Globalization.CultureInfo.InvariantCulture));

            Assert.True(SingleInstance.Acquire());
            SingleInstance.Release();
            Assert.False(File.Exists(path));
        }
    }

    [Fact]
    public void Release_AfterAcquire_RemovesLock()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("si-release-owned");
            Assert.True(SingleInstance.Acquire());
            Assert.True(File.Exists(home.Path(LockFile)));

            SingleInstance.Release();
            Assert.False(File.Exists(home.Path(LockFile)));
        }
    }

    [Fact]
    public void Release_WhenNoLockExists_IsNoOp_AndDoesNotThrow()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("si-release-missing");
            SingleInstance.Release();
            Assert.False(File.Exists(home.Path(LockFile)));
        }
    }

    [Fact]
    public void Release_WhenLockOwnedByOtherPid_LeavesLockIntact()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("si-release-foreign");
            var path = home.Path(LockFile);
            int deadPid = DeadOwnerPid();
            File.WriteAllText(path, deadPid.ToString(System.Globalization.CultureInfo.InvariantCulture));

            SingleInstance.Release();
            Assert.True(File.Exists(path));
            Assert.Equal(
                deadPid.ToString(System.Globalization.CultureInfo.InvariantCulture),
                File.ReadAllText(path).Trim());
        }
    }

    [Fact]
    public void Release_WhenLockIsGarbage_LeavesLockIntact_AndDoesNotThrow()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("si-release-garbage");
            var path = home.Path(LockFile);
            File.WriteAllText(path, "not-a-pid");

            SingleInstance.Release();
            Assert.True(File.Exists(path));
        }
    }

    [Fact]
    public void AcquireRelease_RoundTrip_IsRepeatable()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("si-roundtrip");
            var path = home.Path(LockFile);

            for (int i = 0; i < 3; i++)
            {
                Assert.True(SingleInstance.Acquire());
                Assert.True(File.Exists(path));
                SingleInstance.Release();
                Assert.False(File.Exists(path));
            }
        }
    }

    [Fact]
    public void ForwardArgsToPrimary_WithNoListener_SwallowsError_DoesNotThrow()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("si-forward-nolistener");
            var ex = Record.Exception(() =>
                SingleInstance.ForwardArgsToPrimary(new[] { "sigmashake://open" }));
            Assert.Null(ex);
        }
    }

    [Fact]
    public void ForwardArgsToPrimary_WithEmptyArgs_DoesNotThrow()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("si-forward-empty");
            var ex = Record.Exception(() =>
                SingleInstance.ForwardArgsToPrimary(Array.Empty<string>()));
            Assert.Null(ex);
        }
    }

    [Fact]
    public async Task ForwardArgsToPrimary_WithListener_DeliversArgvAsJsonLine()
    {
        string pipeName = "sigmashake-desktop-test-" + Guid.NewGuid().ToString("N");
        var args = new[] { "sigmashake://deep/link", "--flag", "value with space" };

        using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(5));
        await using var server = ArgvPipe.CreateServer(pipeName);

        var serverTask = Task.Run(async () =>
        {
            await server.WaitForConnectionAsync(cts.Token);
            using var reader = new StreamReader(server, Encoding.UTF8, false, 1024, leaveOpen: true);
            var line = await reader.ReadLineAsync();
            return line;
        });

        await Task.Delay(50);
        SingleInstance.ForwardArgsToPrimary(args, pipeName);

        var received = await serverTask;
        Assert.NotNull(received);
        Assert.StartsWith("[", received!.TrimStart());
        Assert.Contains("sigmashake://deep/link", received);
        Assert.Contains("--flag", received);
        Assert.Contains("value with space", received);

        using var doc = System.Text.Json.JsonDocument.Parse(received);
        var arr = doc.RootElement;
        Assert.Equal(System.Text.Json.JsonValueKind.Array, arr.ValueKind);
        Assert.Equal(3, arr.GetArrayLength());
        Assert.Equal("sigmashake://deep/link", arr[0].GetString());
        Assert.Equal("--flag", arr[1].GetString());
        Assert.Equal("value with space", arr[2].GetString());
    }
}
