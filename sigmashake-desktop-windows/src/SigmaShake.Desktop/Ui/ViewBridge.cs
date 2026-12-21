using System.Diagnostics.CodeAnalysis;
using System.Text.Json;
using Microsoft.Web.WebView2.WinForms;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Rpc;
using Ssfw;

namespace SigmaShake.Desktop.Ui;

public sealed class ViewBridge : IRpcRegistrar
{
    private readonly WebView2 _web;
    private readonly Dictionary<string, Func<JsonElement, Task<object?>>> _handlers = new();
    private bool _attached;
    private readonly SsfwEvents _events = new();
    private readonly RpcRateLimiter _limiter = RpcRateLimiter.CreateDefault();
    private readonly string _window;
    private readonly SsfwGateway _gateway;

    public ViewBridge(WebView2 web, string window = "setup")
    {
        _web = web;
        _window = window;
        _gateway = new SsfwGateway(new SsfwHost(name => _handlers.TryGetValue(name, out var h) ? h : null));
    }

    public void Register(string method, Func<JsonElement, Task<object?>> handler)
    {
        _handlers[method] = handler;
    }

    public void Attach()
    {
        if (_attached)
        {
            return;
        }

        if (_web.CoreWebView2 is null)
        {
            _web.CoreWebView2InitializationCompleted += (_, e) =>
            {
                if (e.IsSuccess)
                {
                    AttachCore();
                }
            };
            return;
        }

        AttachCore();
    }

    [ExcludeFromCodeCoverage]
    private void AttachCore()
    {
        if (_attached)
        {
            return;
        }

        _web.CoreWebView2.WebMessageReceived += OnWebMessageReceived;
        _attached = true;
    }

    internal static bool IsAllowedMessageOrigin(string? source) =>
        RpcAdmission.IsAllowedOrigin(source, WebHost.VirtualHost);

    [ExcludeFromCodeCoverage]
    private async void OnWebMessageReceived(object? sender, Microsoft.Web.WebView2.Core.CoreWebView2WebMessageReceivedEventArgs e)
    {
        string? text = null;
        if (IsAllowedMessageOrigin(e.Source))
        {
            try
            {
                text = e.TryGetWebMessageAsString();
            }
            catch (Exception)
            {
            }
        }

        var reply = await HandleMessageAsync(e.Source, text).ConfigureAwait(true);
        if (reply is not null)
        {
            PostJson(reply);
        }
    }

    internal async Task<string?> HandleMessageAsync(string? source, string? text)
    {
        if (!IsAllowedMessageOrigin(source))
        {
            Logging.Log($"ViewBridge: dropped web message from disallowed origin: {source}");
            SecurityEvents.Log("rpc_origin_rejected", "warn", ("channel", "setup"), ("origin", SsfwGateway.OriginOf(source)));
            return null;
        }

        if (text is null)
        {
            Logging.Log("ViewBridge: dropped a web message that is not a string");
            return null;
        }

        return await HandleV1Async(text, source).ConfigureAwait(true);
    }

    internal async Task<string?> HandleV1Async(string text, string? source)
    {
        var kind = RpcAdmission.AdmitText(text, RpcLimits.MaxMessageChars, _limiter);
        if (kind != RpcAdmitKind.Admitted)
        {
            Logging.Log(kind == RpcAdmitKind.RateLimited
                ? "ViewBridge: rate limit hit; dropped a v1 message"
                : $"ViewBridge: dropped a v1 message ({kind}, {text.Length} chars, cap {RpcLimits.MaxMessageChars})");
            return null;
        }

        return await _gateway.DispatchAsync(text, _window, source).ConfigureAwait(true);
    }

    public void SendEvent(SsfwEvent evt, ISsfwValue payload)
    {
        RunOnUi(core => EventEnvelope(evt, payload, core.Source));
    }

    internal string? EventEnvelope(SsfwEvent evt, ISsfwValue payload, string? source) =>
        _events.Emit(evt, payload, _window, SsfwGateway.OriginOf(source));

    public void SendSetupStatus(SetupStatus status)
    {
        SendEvent(SsfwEvent.SetupStatus, SsfwEvents.ToPayload(status));
    }

    private void PostJson(string json)
    {
        RunOnUi(_ => json);
    }

    [ExcludeFromCodeCoverage]
    private void RunOnUi(Func<Microsoft.Web.WebView2.Core.CoreWebView2, string?> build)
    {
        void Run()
        {
            try
            {
                if (_web.CoreWebView2 is { } core && build(core) is { } json)
                {
                    core.PostWebMessageAsJson(json);
                }
            }
            catch (Exception ex)
            {
                Logging.Log($"ViewBridge: post to the page failed: {ex}");
            }
        }

        if (_web.IsDisposed)
        {
            return;
        }

        if (_web.InvokeRequired)
        {
            try
            {
                _web.BeginInvoke((Action)Run);
            }
            catch (Exception ex)
            {
                Logging.Log($"ViewBridge: BeginInvoke failed: {ex}");
            }
        }
        else
        {
            Run();
        }
    }
}
