using System.Text.Json;

namespace SigmaShake.Desktop.Rpc;

public interface IRpcRegistrar
{
    void Register(string method, Func<JsonElement, Task<object?>> handler);
}

public interface ISetupHost
{
    SetupStatus? LastStatus { get; }

    string Version { get; }

    Task RetryStartupAsync();

    void OpenStartupLog();

    void OpenExternalUrl(string url);
}

public interface IWizardHost
{
    int? DashboardPort { get; }

    string DefaultProjectDir();

    (bool ok, string? path, string? reason) PickDirectory(string startDir, string title);

    void ShowMainWindow(string path);

    void FlushPendingFileOpens();

    void CloseWizard();
}
