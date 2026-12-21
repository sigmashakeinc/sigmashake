using System.Globalization;
using System.IO.Pipes;
using System.Text;
using System.Text.Json;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;

namespace SigmaShake.Desktop.Integration;

public static class SingleInstance
{
    private const string PipeName = "sigmashake-desktop";

    private static string LockPath() => Path.Combine(Paths.SigmashakeHome(), "desktop.lock");

    public static bool IsSigmaShakeDesktopCmdline(string cmdline)
    {
        var c = cmdline.ToLowerInvariant();
        return c.Contains("com.sigmashake.desktop") || c.Contains("sigmashakedesktop");
    }

    private static bool OwnerIsLiveInstance(int owner)
    {
        var liveness = ProcQuery.ProcessSignalable(owner);
        if (liveness == ProcQuery.Liveness.Dead || liveness == ProcQuery.Liveness.NoSuch)
            return false;
        var cmdline = ProcQuery.ProcessCmdline(owner);
        if (cmdline is null)
            return true;
        return IsSigmaShakeDesktopCmdline(cmdline);
    }

    public static bool Acquire()
    {
        var path = LockPath();
        try
        {
            Directory.CreateDirectory(Paths.SigmashakeHome());
        }
        catch
        {
        }

        if (TryCreateLock(path))
            return true;

        int owner = ReadOwner(path);
        if (owner <= 0)
        {
            return false;
        }
        if (owner == CurrentPid())
            return true;
        if (OwnerIsLiveInstance(owner))
            return false;

        try
        {
            File.Delete(path);
        }
        catch
        {
        }
        return TryCreateLock(path);
    }

    public static void Release()
    {
        try
        {
            var path = LockPath();
            if (!File.Exists(path))
                return;
            var owner = ReadOwner(path);
            if (owner == CurrentPid())
                File.Delete(path);
        }
        catch
        {
        }
    }

    private static bool TryCreateLock(string path)
    {
        try
        {
            using var fs = new FileStream(
                path,
                FileMode.CreateNew,
                FileAccess.Write,
                FileShare.None);
            var bytes = Encoding.UTF8.GetBytes(CurrentPid().ToString(CultureInfo.InvariantCulture));
            fs.Write(bytes, 0, bytes.Length);
            return true;
        }
        catch (IOException) when (File.Exists(path))
        {
            return false;
        }
        catch
        {
            return true;
        }
    }

    private static int ReadOwner(string path)
    {
        try
        {
            var text = File.ReadAllText(path).Trim();
            if (int.TryParse(text, NumberStyles.Integer, CultureInfo.InvariantCulture, out var owner))
                return owner;
        }
        catch
        {
        }
        return -1;
    }

    private static int CurrentPid() => Environment.ProcessId;

    public static void ForwardArgsToPrimary(string[] args) =>
        ForwardArgsToPrimary(args, PipeName);

    internal static void ForwardArgsToPrimary(string[] args, string pipeName)
    {
        try
        {
            using var client = ArgvPipe.CreateClient(pipeName);
            client.Connect(1000);
            var line = JsonSerializer.Serialize(args, JsonOpts) + "\n";
            var bytes = Encoding.UTF8.GetBytes(line);
            client.Write(bytes, 0, bytes.Length);
            client.Flush();
        }
        catch (Exception e)
        {
            Logging.Log($"[single-instance] forward to primary failed: {e.Message}");
        }
    }

    private static readonly JsonSerializerOptions JsonOpts = new();
}
