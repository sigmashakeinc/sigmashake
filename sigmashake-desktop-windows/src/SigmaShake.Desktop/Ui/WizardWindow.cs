using System.Diagnostics.CodeAnalysis;
using SigmaShake.Desktop.Rpc;

namespace SigmaShake.Desktop.Ui;

[ExcludeFromCodeCoverage]
public sealed class WizardWindow : DesktopWindow
{
    protected override string WindowId => "wizard";

    private const string Url = "https://app.sigmashake.local/views/wizard/index.html";

    private readonly WizardRpcHandler _handler;

    public WizardWindow(IWizardHost host)
        : base(1040, 760)
    {
        Text = "Welcome to SigmaShake";
        _handler = new WizardRpcHandler(host);
    }

    public Task LoadAsync()
    {
        return InitializeAsync(Url, mapAppRoot: true, withBridge: true);
    }

    protected override void ConfigureBridge(ViewBridge bridge)
    {
        _handler.Register(bridge);
    }
}
