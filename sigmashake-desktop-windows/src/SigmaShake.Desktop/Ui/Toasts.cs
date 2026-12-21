using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Integration;

namespace SigmaShake.Desktop.Ui;

public static class Toasts
{
    private static NotifyIcon? _icon;
    private static readonly object _lock = new();

    public static void ShowNotification(string title, string body)
    {
        NotificationPreference.Deliver(() => ShowBalloonNow(title, body));
    }

    private static void ShowBalloonNow(string title, string body)
    {
        if (ToastNotifier.TryShow(title, body, action: null) != ToastResult.Failed)
        {
            return;
        }

        try
        {
            var icon = EnsureIcon();
            if (icon is null)
            {
                return;
            }

            icon.BalloonTipTitle = title;
            icon.BalloonTipText = body;
            icon.ShowBalloonTip(5000, title, body, ToolTipIcon.None);
        }
        catch (Exception ex)
        {
            Logging.Log($"Toasts: balloon failed: {ex}");
        }
    }

    private static NotifyIcon? EnsureIcon()
    {
        lock (_lock)
        {
            if (_icon is not null)
            {
                return _icon;
            }

            try
            {
                _icon = new NotifyIcon
                {
                    Icon = LoadIcon(),
                    Visible = true,
                    Text = "SigmaShake Desktop",
                };
            }
            catch (Exception ex)
            {
                Logging.Log($"Toasts: NotifyIcon init failed: {ex}");
                _icon = null;
            }

            return _icon;
        }
    }

    private static Icon LoadIcon()
    {
        try
        {
            var icoPath = Path.Combine(AppContext.BaseDirectory, "assets", "tray-icon.ico");
            if (File.Exists(icoPath))
            {
                return new Icon(icoPath);
            }
        }
        catch
        {
        }

        return SystemIcons.Application;
    }
}
