using System;
using System.IO;
using SigmaShake.Desktop.Update;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class RollbackTests
{

    [Fact]
    public void ParseState_ValidJson_RoundTripsAllFields()
    {
        var json = "{\"previousVersion\":\"1.0.17\",\"retainedBinary\":\"C:\\\\app\\\\SigmaShakeDesktop.prev\",\"recordedAt\":\"2026-08-14T00:00:00.0000000Z\"}";

        var state = Rollback.ParseState(json);

        Assert.NotNull(state);
        Assert.Equal("1.0.17", state!.PreviousVersion);
        Assert.Equal(@"C:\app\SigmaShakeDesktop.prev", state.RetainedBinary);
        Assert.Equal("2026-08-14T00:00:00.0000000Z", state.RecordedAt);
    }

    [Theory]
    [InlineData("{ not valid json :::")]
    [InlineData("")]
    [InlineData("null")]
    public void ParseState_MalformedOrEmpty_ReturnsNull(string json)
    {
        Assert.Null(Rollback.ParseState(json));
    }

    [Fact]
    public void SerializeState_ThenParseState_IsIdentity()
    {
        var state = new RollbackState("1.0.16", @"C:\app\SigmaShakeDesktop.prev", "2026-08-14T00:00:00.0000000Z");

        var round = Rollback.ParseState(Rollback.SerializeState(state));

        Assert.Equal(state, round);
    }

    [Fact]
    public void FormatWouldRestore_MatchesLinuxMessageShape()
    {
        var state = new RollbackState("1.0.16", @"C:\app\SigmaShakeDesktop.prev", "2026-08-14T00:00:00Z");

        var msg = Rollback.FormatWouldRestore(state, "1.0.17");

        Assert.Equal(
            "Would restore SigmaShake Desktop 1.0.16 (you have 1.0.17). " +
            @"Retained at C:\app\SigmaShakeDesktop.prev, recorded 2026-08-14T00:00:00Z.",
            msg);
    }

    [Fact]
    public void FormatRestored_MatchesLinuxMessageShape()
    {
        var state = new RollbackState("1.0.16", @"C:\app\SigmaShakeDesktop.prev", "2026-08-14T00:00:00Z");

        var msg = Rollback.FormatRestored(state, "1.0.17");

        Assert.Equal(
            "Restored SigmaShake Desktop 1.0.16 (you had 1.0.17). " +
            @"Retained at C:\app\SigmaShakeDesktop.prev, recorded 2026-08-14T00:00:00Z.",
            msg);
    }

    [Fact]
    public void ReadState_NoFile_ReturnsNull()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-read-absent");
            Assert.Null(Rollback.ReadState());
        }
    }

    [Fact]
    public void ReadState_MalformedFile_ReturnsNull()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-read-malformed");
            Directory.CreateDirectory(Path.GetDirectoryName(Rollback.StatePath())!);
            File.WriteAllText(Rollback.StatePath(), "{ not valid json");

            Assert.Null(Rollback.ReadState());
        }
    }

    [Fact]
    public void WriteState_ThenReadState_RoundTrips()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-write-roundtrip");
            var state = new RollbackState("1.0.16", @"C:\app\SigmaShakeDesktop.prev", "2026-08-14T00:00:00Z");

            Rollback.WriteState(state);
            var read = Rollback.ReadState();

            Assert.Equal(state, read);
            Assert.EndsWith(
                Path.Combine("desktop-update-state", "rollback.json"),
                Rollback.StatePath(),
                StringComparison.OrdinalIgnoreCase);
        }
    }

    [Fact]
    public void ReadState_FileLockedByAnotherHandle_ReturnsNull_DoesNotThrow()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-read-locked");
            var path = Rollback.StatePath();
            Directory.CreateDirectory(Path.GetDirectoryName(path)!);
            File.WriteAllText(path, Rollback.SerializeState(new RollbackState("1.0.16", @"C:\x.prev", "2026-08-14T00:00:00Z")));
            using var hold = new FileStream(path, FileMode.Open, FileAccess.ReadWrite, FileShare.None);

            RollbackState? state = null;
            var ex = Record.Exception(() => state = Rollback.ReadState());

            Assert.Null(ex);
            Assert.Null(state);
        }
    }

    [Fact]
    public void WriteState_DestinationLocked_FallsBackWithoutThrowing_CleansUpTmp()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-write-locked");
            var path = Rollback.StatePath();
            Directory.CreateDirectory(Path.GetDirectoryName(path)!);
            File.WriteAllText(path, "{}");
            using var hold = new FileStream(path, FileMode.Open, FileAccess.ReadWrite, FileShare.None);

            var ex = Record.Exception(() =>
                Rollback.WriteState(new RollbackState("1.0.17", @"C:\y.prev", "2026-08-14T00:00:00Z")));

            Assert.Null(ex);
            var tmp = $"{path}.{Environment.ProcessId}.tmp";
            Assert.False(File.Exists(tmp));
        }
    }

    [Fact]
    public void Check_Packaged_AlwaysStoreManaged_RegardlessOfState()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-check-packaged");
            Rollback.WriteState(new RollbackState("1.0.16", @"C:\app\SigmaShakeDesktop.prev", "2026-08-14T00:00:00Z"));

            var result = Rollback.Check("1.0.17", packaged: true);

            Assert.Equal(RollbackOutcome.StoreManaged, result.Outcome);
            Assert.Equal(Rollback.StoreManagedMessage, result.Message);
            Assert.Equal(1, result.ExitCode);
        }
    }

    [Fact]
    public void Check_Unpackaged_NoState_NoRollbackPoint_ExitOne()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-check-nostate");

            var result = Rollback.Check("1.0.17", packaged: false);

            Assert.Equal(RollbackOutcome.NoRollbackPoint, result.Outcome);
            Assert.Equal(Rollback.NoRollbackPointMessage, result.Message);
            Assert.Equal(1, result.ExitCode);
        }
    }

    [Fact]
    public void Check_StateExists_RetainedBinaryMissing_PrevBinaryMissing_ExitOne()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-check-missingbin");
            var missingPath = home.Path("nonexistent.prev");
            Rollback.WriteState(new RollbackState("1.0.16", missingPath, "2026-08-14T00:00:00Z"));

            var result = Rollback.Check("1.0.17", packaged: false);

            Assert.Equal(RollbackOutcome.PrevBinaryMissing, result.Outcome);
            Assert.Equal(1, result.ExitCode);
        }
    }

    [Fact]
    public void Check_StateExists_RetainedBinaryPresent_WouldRestore_ExitZero()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-check-ok");
            var prevPath = home.Path("SigmaShakeDesktop.prev");
            File.WriteAllText(prevPath, "old-binary-bytes");
            Rollback.WriteState(new RollbackState("1.0.16", prevPath, "2026-08-14T00:00:00Z"));

            var result = Rollback.Check("1.0.17", packaged: false);

            Assert.Equal(RollbackOutcome.WouldRestore, result.Outcome);
            Assert.Equal(0, result.ExitCode);
            Assert.Contains("1.0.16", result.Message);
            Assert.Contains("1.0.17", result.Message);
        }
    }

    [Fact]
    public void TryRetainCurrentBinary_CopiesExeToPrevSibling_AndWritesState()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-retain");
            var dir = TestEnv.NewTempDir("rollback-retain-exe");
            try
            {
                var exePath = Path.Combine(dir, "SigmaShakeDesktop.exe");
                File.WriteAllText(exePath, "current-exe-bytes");

                var ok = Rollback.TryRetainCurrentBinary(exePath, "1.0.17", out var error);

                Assert.True(ok, error);
                var prevPath = Rollback.PrevBinaryPath(exePath);
                Assert.True(File.Exists(prevPath));
                Assert.Equal("current-exe-bytes", File.ReadAllText(prevPath));

                var state = Rollback.ReadState();
                Assert.NotNull(state);
                Assert.Equal("1.0.17", state!.PreviousVersion);
                Assert.Equal(prevPath, state.RetainedBinary);
                Assert.False(string.IsNullOrEmpty(state.RecordedAt));
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void TryRetainCurrentBinary_MissingExe_FailsWithError_NoStateWritten()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-retain-missing");
            var dir = TestEnv.NewTempDir("rollback-retain-missing-exe");
            try
            {
                var exePath = Path.Combine(dir, "does-not-exist.exe");

                var ok = Rollback.TryRetainCurrentBinary(exePath, "1.0.17", out var error);

                Assert.False(ok);
                Assert.False(string.IsNullOrEmpty(error));
                Assert.Null(Rollback.ReadState());
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void TryRetainCurrentBinary_OverwritesAPriorRetainedBinary()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-retain-overwrite");
            var dir = TestEnv.NewTempDir("rollback-retain-overwrite-exe");
            try
            {
                var exePath = Path.Combine(dir, "SigmaShakeDesktop.exe");
                File.WriteAllText(exePath, "version-A-bytes");
                Assert.True(Rollback.TryRetainCurrentBinary(exePath, "1.0.16", out _));

                File.WriteAllText(exePath, "version-B-bytes");
                Assert.True(Rollback.TryRetainCurrentBinary(exePath, "1.0.17", out _));

                var prevPath = Rollback.PrevBinaryPath(exePath);
                Assert.Equal("version-B-bytes", File.ReadAllText(prevPath));
                Assert.Equal("1.0.17", Rollback.ReadState()!.PreviousVersion);
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void TryRetainCurrentBinary_PrevPathIsBlockedDirectory_FailsWithError_NoCrash()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-retain-blocked");
            var dir = TestEnv.NewTempDir("rollback-retain-blocked-exe");
            try
            {
                var exePath = Path.Combine(dir, "SigmaShakeDesktop.exe");
                File.WriteAllText(exePath, "current-exe-bytes");
                var prevPath = Rollback.PrevBinaryPath(exePath);
                Directory.CreateDirectory(prevPath);

                bool ok = true;
                string? error = null;
                var ex = Record.Exception(() => ok = Rollback.TryRetainCurrentBinary(exePath, "1.0.17", out error));

                Assert.Null(ex);
                Assert.False(ok);
                Assert.False(string.IsNullOrEmpty(error));
                Assert.Null(Rollback.ReadState());
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void Perform_Packaged_RefusesWithoutTouchingFilesystem()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-perform-packaged");
            var dir = TestEnv.NewTempDir("rollback-perform-packaged-exe");
            try
            {
                var exePath = Path.Combine(dir, "SigmaShakeDesktop.exe");
                File.WriteAllText(exePath, "current-exe-bytes");
                Rollback.WriteState(new RollbackState("1.0.16", Rollback.PrevBinaryPath(exePath), "2026-08-14T00:00:00Z"));

                var result = Rollback.Perform(exePath, "1.0.17", packaged: true);

                Assert.Equal(RollbackOutcome.StoreManaged, result.Outcome);
                Assert.Equal(1, result.ExitCode);
                Assert.Equal("current-exe-bytes", File.ReadAllText(exePath));
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void Perform_NoRollbackPoint_RefusesWithoutTouchingFilesystem()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-perform-nostate");
            var dir = TestEnv.NewTempDir("rollback-perform-nostate-exe");
            try
            {
                var exePath = Path.Combine(dir, "SigmaShakeDesktop.exe");
                File.WriteAllText(exePath, "current-exe-bytes");

                var result = Rollback.Perform(exePath, "1.0.17", packaged: false);

                Assert.Equal(RollbackOutcome.NoRollbackPoint, result.Outcome);
                Assert.Equal(Rollback.NoRollbackPointMessage, result.Message);
                Assert.Equal(1, result.ExitCode);
                Assert.Equal("current-exe-bytes", File.ReadAllText(exePath));
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void Perform_ValidRollbackPoint_SwapsExeContent_KeepsPrevAndStateForIdempotency()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-perform-ok");
            var dir = TestEnv.NewTempDir("rollback-perform-ok-exe");
            try
            {
                var exePath = Path.Combine(dir, "SigmaShakeDesktop.exe");
                var prevPath = Rollback.PrevBinaryPath(exePath);
                File.WriteAllText(exePath, "current-version-1.0.17-bytes");
                File.WriteAllText(prevPath, "previous-version-1.0.16-bytes");
                Rollback.WriteState(new RollbackState("1.0.16", prevPath, "2026-08-14T00:00:00Z"));

                var result = Rollback.Perform(exePath, "1.0.17", packaged: false);

                Assert.Equal(RollbackOutcome.Restored, result.Outcome);
                Assert.Equal(0, result.ExitCode);
                Assert.Contains("1.0.16", result.Message);

                Assert.Equal("previous-version-1.0.16-bytes", File.ReadAllText(exePath));
                Assert.True(File.Exists(prevPath));
                Assert.Equal("previous-version-1.0.16-bytes", File.ReadAllText(prevPath));
                Assert.NotNull(Rollback.ReadState());
                Assert.False(File.Exists(exePath + ".rollback-old"));
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void Perform_EmptyExePath_ReturnsFailed_ValidRollbackPointOtherwise()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-perform-emptyexe");
            var prevPath = home.Path("SigmaShakeDesktop.prev");
            File.WriteAllText(prevPath, "previous-bytes");
            Rollback.WriteState(new RollbackState("1.0.16", prevPath, "2026-08-14T00:00:00Z"));

            var result = Rollback.Perform(string.Empty, "1.0.17", packaged: false);

            Assert.Equal(RollbackOutcome.Failed, result.Outcome);
            Assert.Contains("executable path unavailable", result.Message);
            Assert.NotNull(Rollback.ReadState());
            Assert.True(File.Exists(prevPath));
        }
    }

    [Fact]
    public void Perform_CopyBackFails_RecoversOriginalExeAtItsPath_ReturnsFailed()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-perform-copyfail");
            var dir = TestEnv.NewTempDir("rollback-perform-copyfail-exe");
            try
            {
                var exePath = Path.Combine(dir, "SigmaShakeDesktop.exe");
                var prevPath = Rollback.PrevBinaryPath(exePath);
                File.WriteAllText(exePath, "current-version-bytes");
                File.WriteAllText(prevPath, "previous-version-bytes");
                Rollback.WriteState(new RollbackState("1.0.16", prevPath, "2026-08-14T00:00:00Z"));

                RollbackResult result;
                using (var hold = new FileStream(prevPath, FileMode.Open, FileAccess.Read, FileShare.None))
                {
                    result = Rollback.Perform(exePath, "1.0.17", packaged: false);
                }

                Assert.Equal(RollbackOutcome.Failed, result.Outcome);
                Assert.Contains("rollback failed", result.Message);
                Assert.True(File.Exists(exePath));
                Assert.Equal("current-version-bytes", File.ReadAllText(exePath));
                Assert.False(File.Exists(exePath + ".rollback-old"));
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void Perform_RunTwice_SecondRunIsSafeNoOp_SameOutcome()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-perform-idempotent");
            var dir = TestEnv.NewTempDir("rollback-perform-idempotent-exe");
            try
            {
                var exePath = Path.Combine(dir, "SigmaShakeDesktop.exe");
                var prevPath = Rollback.PrevBinaryPath(exePath);
                File.WriteAllText(exePath, "current-version-1.0.17-bytes");
                File.WriteAllText(prevPath, "previous-version-1.0.16-bytes");
                Rollback.WriteState(new RollbackState("1.0.16", prevPath, "2026-08-14T00:00:00Z"));

                var first = Rollback.Perform(exePath, "1.0.17", packaged: false);
                var second = Rollback.Perform(exePath, "1.0.16", packaged: false);

                Assert.Equal(RollbackOutcome.Restored, first.Outcome);
                Assert.Equal(RollbackOutcome.Restored, second.Outcome);
                Assert.Equal("previous-version-1.0.16-bytes", File.ReadAllText(exePath));
                Assert.True(File.Exists(prevPath));
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }
}
