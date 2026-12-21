namespace SigmaShake.Desktop.Core;

internal sealed class PortRevokeReactor
{
    private readonly Action<Action> _runOnUi;
    private readonly Func<string?> _windowSource;
    private readonly Action _leaveOrigin;
    private readonly Action<string> _recoverStartup;

    public PortRevokeReactor(
        Action<Action> runOnUi, Func<string?> windowSource, Action leaveOrigin, Action<string> recoverStartup)
    {
        _runOnUi = runOnUi;
        _windowSource = windowSource;
        _leaveOrigin = leaveOrigin;
        _recoverStartup = recoverStartup;
    }

    public void OnPortRevoked(int port)
    {
        _runOnUi(() =>
        {
            if (DashboardOriginPolicy.MustLeave(_windowSource(), port))
            {
                _leaveOrigin();
            }
        });
        _recoverStartup("port revoked");
    }

    public void OnNoLivePort(string why)
    {
        _runOnUi(() =>
        {
            if (DashboardOriginPolicy.LoopbackPort(_windowSource()) is not null)
            {
                _leaveOrigin();
            }
        });
        _recoverStartup(why);
    }
}
