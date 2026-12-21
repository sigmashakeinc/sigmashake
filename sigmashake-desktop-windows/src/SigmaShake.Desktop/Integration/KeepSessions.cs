using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Integration;

public static class KeepSessions
{
    public static bool Available(bool packaged) => !packaged;

    public static bool IsEnabled() => Autostart.ReadKeepSessionsPref() ?? false;

    public static void SetEnabled(bool keep) => Autostart.WriteKeepSessionsPref(keep);

    public static bool IsActive(bool packaged) => Available(packaged) && IsEnabled();

    public static bool IsActive() => IsActive(AppPackage.IsPackaged);

    public static bool KeepsOnShutdown(string initiator, bool active) =>
        active && initiator is not ("quit-and-stop" or "rollback" or "update");

    public static string RowLabel(bool enabled) =>
        enabled ? "Do Not Keep Terminal Sessions After Quit" : "Keep Terminal Sessions After Quit";

    public static bool? TrayState(bool packaged) => Available(packaged) ? IsEnabled() : null;

    internal readonly record struct ToggleResult(bool Changed, bool Enabled, bool Applied);

    internal static ToggleResult Toggle(bool packaged, Func<bool> read, Action<bool> write, Func<bool> apply)
    {
        if (!Available(packaged)) return new ToggleResult(false, false, false);
        var next = !read();
        write(next);
        return new ToggleResult(true, next, apply());
    }

    internal static (string Title, string Body) ToastText(ToggleResult result)
    {
        var title = result.Enabled ? "Terminal sessions stay after quit" : "Quit ends terminal sessions";
        var body = result.Applied
            ? (result.Enabled
                ? "The ssg serve and daemon keep running when you quit. The next start takes them over."
                : "The ssg serve and daemon end when you quit.")
            : "The change could not be fully applied. See the log (View Logs).";
        return (title, body);
    }
}
