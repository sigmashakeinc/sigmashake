using Microsoft.Win32;
using Ssfw;

namespace SigmaShake.Desktop.Core;

internal sealed class WakeRefresh
{
    private readonly Func<long> _nowMs;
    private readonly Func<TimeSpan, Task<bool>> _checkHealth;
    private readonly Action _reloadView;
    private readonly Action _showServeDown;
    private readonly Action<string> _log;
    private long _lastHandledMs = -1;

    public WakeRefresh(
        Func<long> nowMs,
        Func<TimeSpan, Task<bool>> checkHealth,
        Action reloadView,
        Action showServeDown,
        Action<string>? log = null)
    {
        _nowMs = nowMs;
        _checkHealth = checkHealth;
        _reloadView = reloadView;
        _showServeDown = showServeDown;
        _log = log ?? (_ => { });
    }

    internal static bool IsResume(PowerModes mode) => mode == PowerModes.Resume;

    internal long LastHandledMs => Volatile.Read(ref _lastHandledMs);

    public async Task<string> OnResumeAsync()
    {
        var now = _nowMs();
        var last = Volatile.Read(ref _lastHandledMs);

        if (SsfwShell.WakeDecision(last, now, true) == "ignore")
        {
            _log("wake refresh: ignored, a wake event was handled a moment ago");
            return "ignore";
        }

        Volatile.Write(ref _lastHandledMs, now);
        var healthy = false;
        try
        {
            healthy = await _checkHealth(TimeSpan.FromMilliseconds(SsfwShell.WakeHealthTimeoutMs)).ConfigureAwait(false);
        }
        catch (Exception e)
        {
            _log($"wake refresh: the health check failed ({e.GetType().Name}: {e.Message})");
        }

        var decision = SsfwShell.WakeDecision(-1, now, healthy);
        _log($"wake refresh: server healthy={healthy}, action={decision}");
        if (decision == "reload-view")
        {
            _reloadView();
        }
        else
        {
            _showServeDown();
        }

        return decision;
    }
}
