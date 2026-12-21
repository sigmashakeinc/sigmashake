using System.IO;
using System.Text.Json;
using SigmaShake.Desktop.Integration;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class UpdateStateTests
{
    [Fact]
    public void AlreadyNotified_BeforeAnyMark_IsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("update-fresh");
            Assert.False(UpdateState.AlreadyNotified("abc123"));
        }
    }

    [Fact]
    public void MarkNotified_ThenAlreadyNotified_SameHash_IsTrue()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("update-mark");

            UpdateState.MarkNotified("hash-abc", "0.1.57");

            Assert.True(UpdateState.AlreadyNotified("hash-abc"));
        }
    }

    [Fact]
    public void AlreadyNotified_DifferentHash_IsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("update-diff");

            UpdateState.MarkNotified("hash-abc", "0.1.57");

            Assert.False(UpdateState.AlreadyNotified("hash-def"));
        }
    }

    [Fact]
    public void AlreadyNotified_EmptyHash_IsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("update-emptyhash");

            UpdateState.MarkNotified("hash-abc", "0.1.57");

            Assert.False(UpdateState.AlreadyNotified(""));
        }
    }

    [Fact]
    public void MarkNotified_NewHash_OverwritesPriorDedupKey()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("update-overwrite");

            UpdateState.MarkNotified("hash-old", "0.1.50");
            UpdateState.MarkNotified("hash-new", "0.1.60");

            Assert.True(UpdateState.AlreadyNotified("hash-new"));
            Assert.False(UpdateState.AlreadyNotified("hash-old"));
        }
    }

    [Fact]
    public void MarkNotified_PersistsCamelCaseStateFile()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("update-persist");

            UpdateState.MarkNotified("hash-xyz", "0.2.0");

            var path = home.Path("desktop-update-state.json");
            Assert.True(File.Exists(path));

            using var doc = JsonDocument.Parse(File.ReadAllText(path));
            var root = doc.RootElement;
            Assert.Equal("hash-xyz", root.GetProperty("notifiedHash").GetString());
            Assert.Equal("0.2.0", root.GetProperty("notifiedVersion").GetString());
            Assert.True(root.TryGetProperty("notifiedAt", out _));
        }
    }

    [Fact]
    public void State_SurvivesAcrossSeparateCalls_SimulatingRelaunch()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("update-relaunch");

            UpdateState.MarkNotified("hash-persist", "0.3.0");
            Assert.True(UpdateState.AlreadyNotified("hash-persist"));
        }
    }
}
