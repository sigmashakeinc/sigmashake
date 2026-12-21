using System.Diagnostics.CodeAnalysis;
using System.Security;
using System.Text;
using Microsoft.Win32;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Integration;
using Windows.Data.Xml.Dom;
using Windows.UI.Notifications;
using RegistryHive = SigmaShake.Desktop.Integration.RegistryHive;

namespace SigmaShake.Desktop.Ui;

internal enum ToastResult
{
    Shown,

    Suppressed,

    Failed,
}

internal interface IToastBackend
{
    ToastResult Show(string toastXml, Action activated);
}

internal static class ToastNotifier
{
    internal const int MaxTitleChars = 128;
    internal const int MaxBodyChars = 1000;

    internal const string DefaultAction = "open";

    internal static IToastBackend Backend { get; set; } = new WinRtToastBackend();

    internal static Action<string?>? Activate { get; set; }

    internal static string BuildXml(string title, string body) =>
        "<toast activationType=\"foreground\"><visual><binding template=\"ToastGeneric\">"
        + "<text>" + Clean(title, MaxTitleChars) + "</text>"
        + "<text>" + Clean(body, MaxBodyChars) + "</text>"
        + "</binding></visual></toast>";

    internal static string Clean(string text, int max)
    {
        var bounded = text.Length <= max ? text : text[..max];
        var sb = new StringBuilder(bounded.Length);
        foreach (var c in bounded)
        {
            if (c == '\t' || c == '\n' || c == '\r' || c >= ' ')
            {
                sb.Append(c);
            }
        }

        return SecurityElement.Escape(sb.ToString()) ?? "";
    }

    internal static ToastResult TryShow(string title, string body, string? action)
    {
        try
        {
            var target = string.IsNullOrEmpty(action) ? DefaultAction : action;
            return Backend.Show(BuildXml(title, body), () => Activate?.Invoke(target));
        }
        catch (Exception ex)
        {
            Logging.Log($"ToastNotifier: toast failed: {ex.GetType().Name}: {ex.Message}");
            return ToastResult.Failed;
        }
    }

    internal static ToastResult Decide(NotificationSetting setting) => setting switch
    {
        NotificationSetting.Enabled => ToastResult.Shown,
        NotificationSetting.DisabledByManifest => ToastResult.Failed,
        _ => ToastResult.Suppressed,
    };
}

internal static class ToastIdentity
{
    internal const string KeyPath = @"Software\Classes\AppUserModelId\" + AppInfo.BundleId;
    internal const string DisplayName = "SigmaShake Desktop";

    private static bool _registered;

    internal static bool EnsureRegistered(string? iconPath = null)
    {
        if (_registered)
        {
            return true;
        }

        try
        {
            using var key = RegistryHive.CurrentUser().CreateSubKey(KeyPath, writable: true);
            if (key.GetValue("DisplayName") as string != DisplayName)
            {
                key.SetValue("DisplayName", DisplayName, RegistryValueKind.String);
            }

            if (!string.IsNullOrEmpty(iconPath) && key.GetValue("IconUri") as string != iconPath)
            {
                key.SetValue("IconUri", iconPath, RegistryValueKind.String);
            }

            _registered = true;
            return true;
        }
        catch (Exception ex)
        {
            Logging.Log($"ToastIdentity: register failed: {ex.GetType().Name}: {ex.Message}");
            return false;
        }
    }

    internal static void ResetForTests() => _registered = false;
}

[ExcludeFromCodeCoverage]
internal sealed class WinRtToastBackend : IToastBackend
{
    private const int MaxLive = 16;
    private readonly List<ToastNotification> _live = new();
    private readonly object _gate = new();

    public ToastResult Show(string toastXml, Action activated)
    {
        var notifier = CreateNotifier();
        if (notifier is null)
        {
            return ToastResult.Failed;
        }

        var decision = ToastNotifier.Decide(notifier.Setting);
        if (decision != ToastResult.Shown)
        {
            Logging.Log($"ToastNotifier: toast not shown ({notifier.Setting})");
            return decision;
        }

        var doc = new XmlDocument();
        doc.LoadXml(toastXml);
        var toast = new ToastNotification(doc);
        toast.Activated += (_, _) =>
        {
            Release(toast);
            try
            {
                activated();
            }
            catch (Exception ex)
            {
                Logging.Log($"ToastNotifier: click action failed: {ex.GetType().Name}: {ex.Message}");
            }
        };
        toast.Dismissed += (_, _) => Release(toast);
        toast.Failed += (_, _) => Release(toast);
        Keep(toast);
        notifier.Show(toast);
        return ToastResult.Shown;
    }

    private static Windows.UI.Notifications.ToastNotifier? CreateNotifier()
    {
        if (AppPackage.IsPackaged)
        {
            return ToastNotificationManager.CreateToastNotifier();
        }

        var icon = Path.Combine(AppContext.BaseDirectory, "assets", "icon.ico");
        if (!ToastIdentity.EnsureRegistered(File.Exists(icon) ? icon : null))
        {
            return null;
        }

        return ToastNotificationManager.CreateToastNotifier(AppInfo.BundleId);
    }

    private void Keep(ToastNotification toast)
    {
        lock (_gate)
        {
            if (_live.Count >= MaxLive)
            {
                _live.RemoveAt(0);
            }

            _live.Add(toast);
        }
    }

    private void Release(ToastNotification toast)
    {
        lock (_gate)
        {
            _live.Remove(toast);
        }
    }
}
