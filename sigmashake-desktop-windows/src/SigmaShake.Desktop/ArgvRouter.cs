namespace SigmaShake.Desktop;

public enum ArgIntentKind
{
    RaiseDashboard,

    OpenFile,
}

public readonly record struct ArgIntent(ArgIntentKind Kind, string? Path);

public static class ArgvRouter
{
    public static IReadOnlyList<ArgIntent> Classify(string[] args)
    {
        var intents = new List<ArgIntent>();
        if (args is null) return intents;

        foreach (var raw in args)
        {
            if (string.IsNullOrWhiteSpace(raw)) continue;
            var arg = raw.Trim();

            if (arg.StartsWith("sigmashake://", StringComparison.OrdinalIgnoreCase))
            {
                intents.Add(new ArgIntent(ArgIntentKind.RaiseDashboard, null));
                continue;
            }

            string? path = null;
            if (arg.StartsWith("file://", StringComparison.OrdinalIgnoreCase))
            {
                try
                {
                    path = Uri.UnescapeDataString(new Uri(arg).LocalPath);
                }
                catch
                {
                    continue;
                }
            }
            else if (arg.EndsWith(".rules", StringComparison.OrdinalIgnoreCase) && LooksLikePath(arg))
            {
                path = arg;
            }

            if (path is null) continue;
            if (!path.EndsWith(".rules", StringComparison.OrdinalIgnoreCase)) continue;

            intents.Add(new ArgIntent(ArgIntentKind.OpenFile, path));
        }

        return intents;
    }

    internal static bool LooksLikePath(string arg)
    {
        if (arg.Length >= 2 && char.IsLetter(arg[0]) && arg[1] == ':') return true;
        if (arg.StartsWith(@"\\", StringComparison.Ordinal)) return true;
        return arg.Contains('\\') || arg.Contains('/');
    }
}
