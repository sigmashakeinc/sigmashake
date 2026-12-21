using Microsoft.Web.WebView2.Core;
using Ssfw;

namespace SigmaShake.Desktop.Core;

internal enum ViewFailureAction
{
    Ignore,

    Reload,

    Recreate,
}

internal interface IRecoveryHost
{
    void ReloadAfter(long delayMs);

    void RecreateAfter(long delayMs, string? pageHtml);

    void ShowPage(string html);

    void ShowPageAfter(long delayMs, string html);
}

internal sealed class ViewRecovery
{
    private readonly IRecoveryHost _host;
    private readonly Func<long> _nowMs;
    private readonly Func<int> _livePort;
    private readonly Action<string> _log;
    private readonly List<long> _crashes = new();

    private long _terminalRecreateMs = -1;

    private bool _pageShown;

    public ViewRecovery(IRecoveryHost host, Func<long> nowMs, Func<int> livePort, Action<string>? log = null)
    {
        _host = host;
        _nowMs = nowMs;
        _livePort = livePort;
        _log = log ?? (_ => { });
    }

    internal static ViewFailureAction Classify(CoreWebView2ProcessFailedKind kind) => kind switch
    {
        CoreWebView2ProcessFailedKind.RenderProcessExited => ViewFailureAction.Reload,
        CoreWebView2ProcessFailedKind.RenderProcessUnresponsive => ViewFailureAction.Reload,
        CoreWebView2ProcessFailedKind.FrameRenderProcessExited => ViewFailureAction.Reload,
        CoreWebView2ProcessFailedKind.BrowserProcessExited => ViewFailureAction.Recreate,
        _ => ViewFailureAction.Ignore,
    };

    internal int CrashesInWindow => _crashes.Count;

    public void OnProcessFailed(CoreWebView2ProcessFailedKind kind)
    {
        var action = Classify(kind);
        if (action == ViewFailureAction.Ignore)
        {
            _log($"view recovery: process '{kind}' ended, the runtime restarts it");
            return;
        }

        var now = _nowMs();
        _crashes.RemoveAll(time => unchecked(now - time) >= SsfwShell.RecoveryWindowMs);
        var decision = SsfwShell.RecoveryDecision(_crashes, now);
        _crashes.Add(now);

        if (decision.Action == "reload")
        {
            _pageShown = false;
            _log($"view recovery: '{kind}', crash {_crashes.Count}, {action} in {decision.ReloadAfterMs} ms");
            if (action == ViewFailureAction.Recreate)
            {
                _host.RecreateAfter(decision.ReloadAfterMs, null);
            }
            else
            {
                _host.ReloadAfter(decision.ReloadAfterMs);
            }

            return;
        }

        var page = SsfwShell.ErrorPage(SsfwShell.RecoveryTerminalPage, _livePort());
        _log($"view recovery: '{kind}', crash {_crashes.Count} is over the cap of {SsfwShell.RecoveryMaxRetries}, showing the error page");
        if (action == ViewFailureAction.Recreate)
        {
            if (_terminalRecreateMs >= 0 && unchecked(now - _terminalRecreateMs) < SsfwShell.RecoveryWindowMs)
            {
                _log("view recovery: a terminal recreate is already done in this window, no new one");
                return;
            }

            _terminalRecreateMs = now;
            _host.RecreateAfter(0, page);
        }
        else if (!_pageShown)
        {
            _pageShown = true;
            _host.ShowPage(page);
        }
        else
        {
            var wait = SsfwShell.RecoveryBackoffMs().Max();
            _log($"view recovery: the error page shows already, the next show waits {wait} ms");
            _host.ShowPageAfter(wait, page);
        }
    }
}
