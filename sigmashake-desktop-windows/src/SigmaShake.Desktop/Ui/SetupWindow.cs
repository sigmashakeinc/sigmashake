using System.Diagnostics.CodeAnalysis;
using SigmaShake.Desktop.Rpc;

namespace SigmaShake.Desktop.Ui;

[ExcludeFromCodeCoverage]
public sealed class SetupWindow : DesktopWindow
{
    protected override string WindowId => "setup";

    private const string Url = "https://app.sigmashake.local/views/setup/index.html";

    private readonly SetupRpcHandler _handler;

    public SetupWindow(ISetupHost host)
        : this(host, null)
    {
    }

    internal SetupWindow(ISetupHost host, PendingNavigation? pending)
        : base(540, 480)
    {
        Text = "Starting SigmaShake";
        FormBorderStyle = FormBorderStyle.FixedSingle;
        MaximizeBox = false;
        StartPosition = FormStartPosition.CenterScreen;

        _handler = new SetupRpcHandler(host, pending);
    }

    public Task LoadAsync()
    {
        return InitializeAsync(Url, mapAppRoot: true, withBridge: true);
    }

    protected override void ConfigureBridge(ViewBridge bridge)
    {
        _handler.Register(bridge);
    }

    public void EmitStatus(SetupStatus status)
    {
        Bridge?.SendSetupStatus(status);
    }

    public void SendNavigate(string url)
    {
        Bridge?.SendEvent(Ssfw.SsfwEvent.Navigate, new Ssfw.NavigatePayload(url));
    }
}
