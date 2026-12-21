using System;
using System.Windows.Forms;
using SigmaShake.Desktop;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class CrashCaptureTests
{
    [Fact]
    public void OnAppDomainUnhandledException_NeverThrows_WithARealException()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("crash-appdomain-real");
            var args = new UnhandledExceptionEventArgs(
                new InvalidOperationException("simulated background-thread fault"), isTerminating: true);

            var ex = Record.Exception(() => Program.OnAppDomainUnhandledException(null, args));

            Assert.Null(ex);
        }
    }

    [Fact]
    public void OnAppDomainUnhandledException_NeverThrows_WhenIsTerminatingIsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("crash-appdomain-nonterm");
            var args = new UnhandledExceptionEventArgs(new Exception("boom"), isTerminating: false);

            var ex = Record.Exception(() => Program.OnAppDomainUnhandledException(this, args));

            Assert.Null(ex);
        }
    }

    [Fact]
    public void OnAppDomainUnhandledException_SurvivesANonExceptionExceptionObject()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("crash-appdomain-raw");
            var args = new UnhandledExceptionEventArgs("a raw string, not an Exception", isTerminating: true);

            var ex = Record.Exception(() => Program.OnAppDomainUnhandledException(null, args));

            Assert.Null(ex);
        }
    }

    [Fact]
    public void OnAppDomainUnhandledException_SurvivesAThrowingToStringOrMessage()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("crash-appdomain-hostile");
            var args = new UnhandledExceptionEventArgs(new HostileException(), isTerminating: true);

            var ex = Record.Exception(() => Program.OnAppDomainUnhandledException(null, args));

            Assert.Null(ex);
        }
    }

    [Fact]
    public void OnUiThreadException_StillNeverThrows_NowThatItAlsoEmitsCrashTelemetry()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("crash-ui-hostile");
            var args = new ThreadExceptionEventArgs(new HostileException());

            var ex = Record.Exception(() => Program.OnUiThreadException(this, args));

            Assert.Null(ex);
        }
    }

    [Fact]
    public void OnUiThreadException_SurvivesANullExceptionTypeLookup()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("crash-ui-null");
            var args = new ThreadExceptionEventArgs(new InvalidOperationException("simulated UI-thread fault"));

            var ex = Record.Exception(() => Program.OnUiThreadException(null, args));

            Assert.Null(ex);
        }
    }

    private sealed class HostileException : Exception
    {
        public override string ToString() => throw new InvalidOperationException("ToString blew up");
        public override string Message => throw new InvalidOperationException("Message blew up");
    }
}
