using System.Text.Json;

using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Rpc;

public sealed class SetupRpcHandler
{
    private readonly ISetupHost _host;
    private readonly PendingNavigation _pending;

    public SetupRpcHandler(ISetupHost host) : this(host, null)
    {
    }

    internal SetupRpcHandler(ISetupHost host, PendingNavigation? pending)
    {
        _host = host;
        _pending = pending ?? new PendingNavigation();
    }

    public void Register(IRpcRegistrar reg)
    {
        reg.Register("getPendingNavigation", _ =>
            Task.FromResult<object?>(new { url = _pending.Take() }));

        reg.Register("retryStartup", _ =>
        {
            Logging.Log("retryStartup requested");
            _host.RetryStartupAsync().ContinueWith(
                t => Logging.Log($"retry failed: {t.Exception?.GetBaseException().Message}"),
                TaskContinuationOptions.OnlyOnFaulted);
            return Task.FromResult<object?>(new { ok = true });
        });

        reg.Register("openStartupLog", _ =>
        {
            _host.OpenStartupLog();
            return Task.FromResult<object?>(new { ok = true });
        });

        reg.Register("getStartupStatus", _ =>
            Task.FromResult<object?>(_host.LastStatus));

        reg.Register("getAppInfo", _ =>
            Task.FromResult<object?>(new { version = _host.Version }));
    }
}
