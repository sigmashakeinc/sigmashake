using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Integration;

public static class NotificationPreference
{
    public static bool IsEnabled() => Autostart.ReadNotificationsPref() ?? true;

    public static void SetEnabled(bool enabled) => Autostart.WriteNotificationsPref(enabled);

    public const string SecurityAlertsNote =
        "Security alerts (Config Guard and Memory Guard tamper) always show, "
        + "even when this is off.";

    public static bool Deliver(Action show)
    {
        if (!IsEnabled())
        {
            Logging.Log("notifications: balloon not shown - the user turned notifications off");
            return false;
        }

        show();
        return true;
    }

    public static bool DeliverSecurityAlert(Action show)
    {
        if (!IsEnabled())
        {
            Logging.Log("notifications: security alert shown - it ignores the notifications choice");
        }

        show();
        return true;
    }
}
