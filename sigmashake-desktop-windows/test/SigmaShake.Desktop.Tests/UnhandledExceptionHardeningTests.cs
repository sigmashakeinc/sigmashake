using System;
using System.Threading;
using System.Windows.Forms;
using SigmaShake.Desktop;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class UnhandledExceptionHardeningTests
{
    [Fact]
    public void InstallUiExceptionHardening_NeverThrows_AndReturnsAKnownMode()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("hardening-install-nothrow");
            var ex = Record.Exception(() => Program.InstallUiExceptionHardening());
            Assert.Null(ex);
        }
    }

    [Fact]
    public void InstallUiExceptionHardening_ReturnsCatchException_OrAutomaticWhenAlreadyHandled()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("hardening-install-mode");
            var mode = Program.InstallUiExceptionHardening();
            Assert.True(
                mode == UnhandledExceptionMode.CatchException
                    || mode == UnhandledExceptionMode.Automatic,
                $"unexpected mode {mode}");
            Assert.NotEqual(UnhandledExceptionMode.ThrowException, mode);
        }
    }

    [Fact]
    public void OnUiThreadException_DoesNotRethrow_TheCarriedException()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("hardening-ui-carried");
            var args = new ThreadExceptionEventArgs(
                new InvalidOperationException("simulated UI-thread fault (Store/WinRT first-touch)"));

            var ex = Record.Exception(() => Program.OnUiThreadException(this, args));

            Assert.Null(ex);
        }
    }

    [Fact]
    public void OnUiThreadException_SurvivesANullSender()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("hardening-ui-nullsender");
            var args = new ThreadExceptionEventArgs(new Exception("boom"));
            var ex = Record.Exception(() => Program.OnUiThreadException(null, args));
            Assert.Null(ex);
        }
    }

    [Fact]
    public void OnUiThreadException_SurvivesAThrowingToString()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("hardening-ui-hostile");
            var args = new ThreadExceptionEventArgs(new HostileException());
            var ex = Record.Exception(() => Program.OnUiThreadException(this, args));
            Assert.Null(ex);
        }
    }

    private sealed class HostileException : Exception
    {
        public override string ToString() => throw new InvalidOperationException("ToString blew up");
        public override string Message => throw new InvalidOperationException("Message blew up");
    }
}
