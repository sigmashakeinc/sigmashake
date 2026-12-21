using System.Runtime.InteropServices;
using Microsoft.Win32;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Integration;

internal sealed class ShutdownSignals : IDisposable
{
    private readonly Action<string> _onShutdown;
    private readonly Func<PosixSignal, Action<PosixSignalContext>, IDisposable> _register;
    private readonly Action<SessionEndedEventHandler> _subscribe;
    private readonly Action<SessionEndedEventHandler> _unsubscribe;
    private readonly List<IDisposable> _registrations = new();
    private int _fired;
    private bool _sessionEventsHooked;

    internal ShutdownSignals(
        Action<string> onShutdown,
        Func<PosixSignal, Action<PosixSignalContext>, IDisposable>? register = null,
        Action<SessionEndedEventHandler>? subscribe = null,
        Action<SessionEndedEventHandler>? unsubscribe = null)
    {
        _onShutdown = onShutdown;
        _register = register ?? PosixSignalRegistration.Create;
        _subscribe = subscribe ?? (handler => SystemEvents.SessionEnded += handler);
        _unsubscribe = unsubscribe ?? (handler => SystemEvents.SessionEnded -= handler);
    }

    internal const string SourceInterrupt = "sigint";
    internal const string SourceTerminate = "sigterm";
    internal const string SourceBreak = "sigquit";
    internal const string SourceHangup = "sighup";
    internal const string SourceSessionEnd = "session-end";

    internal static readonly (PosixSignal Signal, string Source)[] Signals =
    {
        (PosixSignal.SIGINT, SourceInterrupt),
        (PosixSignal.SIGTERM, SourceTerminate),
        (PosixSignal.SIGQUIT, SourceBreak),
        (PosixSignal.SIGHUP, SourceHangup),
    };

    internal static ShutdownSignals Install(
        Action<string> onShutdown,
        Func<PosixSignal, Action<PosixSignalContext>, IDisposable>? register = null,
        Action<SessionEndedEventHandler>? subscribe = null,
        Action<SessionEndedEventHandler>? unsubscribe = null)
    {
        var signals = new ShutdownSignals(onShutdown, register, subscribe, unsubscribe);
        signals.Register();
        return signals;
    }

    private void Register()
    {
        foreach (var (signal, source) in Signals)
        {
            try
            {
                _registrations.Add(_register(signal, ctx => OnSignal(ctx, source)));
            }
            catch (Exception e) when (e is PlatformNotSupportedException or ArgumentException)
            {
                Logging.Log($"shutdown signals: {signal} is not supported here: {e.Message}");
            }
        }

        try
        {
            _subscribe(OnSessionEnded);
            _sessionEventsHooked = true;
        }
        catch (Exception e)
        {
            Logging.Log($"shutdown signals: the session end event is not available: {e.Message}");
        }
    }

    internal void OnSignal(PosixSignalContext context, string source)
    {
        context.Cancel = true;
        Handle(source);
    }

    internal void OnSessionEnded(object? sender, SessionEndedEventArgs e) => Handle(SourceSessionEnd);

    internal bool Handle(string source)
    {
        if (Interlocked.Exchange(ref _fired, 1) == 1)
        {
            return false;
        }

        try
        {
            _onShutdown(source);
        }
        catch (Exception e)
        {
            Logging.Log($"shutdown signals: the shutdown callback for {source} failed: {e}");
        }

        return true;
    }

    public void Dispose()
    {
        foreach (var registration in _registrations)
        {
            registration.Dispose();
        }

        _registrations.Clear();
        if (_sessionEventsHooked)
        {
            _unsubscribe(OnSessionEnded);
            _sessionEventsHooked = false;
        }
    }
}
