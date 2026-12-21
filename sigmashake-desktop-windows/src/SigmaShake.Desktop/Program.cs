using System.Diagnostics.CodeAnalysis;
using System.Text.Json;
using System.Threading;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Rpc;
using SigmaShake.Desktop.Update;

namespace SigmaShake.Desktop;

internal static class Program
{
    [ExcludeFromCodeCoverage]
    [STAThread]
    private static int Main(string[] args)
    {
        if (TryHandleHeadless(args, out var exitCode))
        {
            return exitCode;
        }

        InstallUiExceptionHardening();

        try
        {
            Application.SetHighDpiMode(HighDpiMode.PerMonitorV2);
        }
        catch (Exception e)
        {
            Logging.Log($"SetHighDpiMode failed: {e.Message}");
        }
        ApplicationConfiguration.Initialize();

        if (ReadOnlyVolumeGuard.Enforce(Environment.ProcessPath ?? "", AppPackage.IsPackaged) is { } blockedExit)
        {
            return blockedExit;
        }

        bool acquired;
        try
        {
            acquired = SingleInstance.Acquire();
        }
        catch (Exception e)
        {
            Logging.Log($"single-instance guard threw: {e}");
            acquired = true;
        }

        if (!acquired)
        {
            Logging.Log("another SigmaShake Desktop instance is already running — forwarding argv + exiting");
            try
            {
                SingleInstance.ForwardArgsToPrimary(args);
            }
            catch (Exception e)
            {
                Logging.Log($"forward to primary failed: {e}");
            }
            return 0;
        }

        AppDomain.CurrentDomain.UnhandledException += OnAppDomainUnhandledException;
        TaskScheduler.UnobservedTaskException += (_, e) =>
        {
            Logging.Log($"unhandledRejection: {e.Exception}");
            e.SetObserved();
        };

        try
        {
            Application.Run(new DesktopApp(args));
        }
        catch (Exception e)
        {
            Logging.Log($"Application.Run threw: {e}");
            try { SingleInstance.Release(); } catch { }
            return 1;
        }

        return 0;
    }

    internal static bool TryHandleHeadless(string[] args, out int exitCode)
    {
        exitCode = 0;
        if (args.Length == 0) return false;

        if (args.Any(a => string.Equals(a, SsfwSelfCheckFlag, StringComparison.OrdinalIgnoreCase)))
        {
            exitCode = RunSsfwSelfCheck(Console.Out, Console.Error);
            return true;
        }

        if (args.Any(a => string.Equals(a, ParitySelfCheck.Flag, StringComparison.OrdinalIgnoreCase)))
        {
            exitCode = ParitySelfCheck.Run(Console.Out, Console.Error);
            return true;
        }

        if (PathRegistration.RunFlag(args, Console.Out) is { } pathExit)
        {
            exitCode = pathExit;
            return true;
        }

        string? sub = null;
        for (var i = 0; i < args.Length; i++)
        {
            var a = args[i];
            if (string.Equals(a, "--version", StringComparison.OrdinalIgnoreCase))
            {
                sub = "version";
                break;
            }
            if (string.Equals(a, "--status", StringComparison.OrdinalIgnoreCase))
            {
                sub = "status";
                break;
            }
            if (string.Equals(a, "--rollback-check", StringComparison.OrdinalIgnoreCase))
            {
                sub = "rollback-check";
                break;
            }
            if (string.Equals(a, "--rollback", StringComparison.OrdinalIgnoreCase))
            {
                sub = "rollback";
                break;
            }
            if (string.Equals(a, "--cli", StringComparison.OrdinalIgnoreCase))
            {
                sub = i + 1 < args.Length ? args[i + 1].Trim().ToLowerInvariant() : "status";
                break;
            }
        }

        if (sub is null) return false;

        switch (sub)
        {
            case "version":
                PrintVersion();
                exitCode = 0;
                return true;
            case "status":
                PrintStatus();
                exitCode = 0;
                return true;
            case "rollback-check":
                exitCode = RunRollback(perform: false);
                return true;
            case "rollback":
                exitCode = RunRollback(perform: true);
                return true;
            default:
                PrintStatus();
                exitCode = 0;
                return true;
        }
    }

    internal const string SsfwSelfCheckFlag = "--ssfw-selfcheck";

    internal static int RunSsfwSelfCheck(TextWriter output, TextWriter error)
    {
        try
        {
            var gateway = new SsfwGateway(new SsfwHost(static _ => null));
            var line = gateway.SelfCheckLineAsync().GetAwaiter().GetResult();
            output.WriteLine(line);
            output.Flush();
            return SsfwGateway.IsOk(line) ? 0 : 1;
        }
        catch (Exception e)
        {
            error.WriteLine($"ssfw self check failed: {e.Message}");
            return 1;
        }
    }

    internal static UnhandledExceptionMode InstallUiExceptionHardening()
    {
        var mode = UnhandledExceptionMode.CatchException;
        try
        {
            Application.SetUnhandledExceptionMode(UnhandledExceptionMode.CatchException);
        }
        catch (Exception e)
        {
            Logging.Log($"SetUnhandledExceptionMode failed: {e.Message}");
            mode = UnhandledExceptionMode.Automatic;
        }
        Application.ThreadException += OnUiThreadException;
        return mode;
    }

    internal static void OnUiThreadException(object? sender, ThreadExceptionEventArgs e)
    {
        Telemetry.Shared.EmitCrash(e.Exception?.GetType().FullName, terminating: false);
        try
        {
            Logging.Log($"threadException (UI): {e.Exception}");
        }
        catch
        {
        }
    }

    internal static void OnAppDomainUnhandledException(object? sender, UnhandledExceptionEventArgs e)
    {
        var ex = e.ExceptionObject as Exception;
        Telemetry.Shared.EmitCrash(ex?.GetType().FullName, terminating: e.IsTerminating);
        try
        {
            Logging.Log($"uncaughtException (terminating={e.IsTerminating}): {ex?.Message ?? e.ExceptionObject}\n{ex?.StackTrace}");
        }
        catch
        {
        }
    }

    internal static void PrintVersion()
    {
        var payload = new
        {
            command = "version",
            ok = true,
            name = "sigmashake-desktop-windows",
            version = AppInfo.Version,
            platform = "win32",
            arch = AppInfo.Arch,
        };
        Console.WriteLine(JsonSerializer.Serialize(payload, JsonOpts));
    }

    internal static void PrintStatus()
    {
        var home = Paths.SigmashakeHome();
        var wizardPath = Path.Combine(home, "wizard.json");

        object? wizardState = null;
        var wizardExists = false;
        try
        {
            if (File.Exists(wizardPath))
            {
                using var doc = JsonDocument.Parse(File.ReadAllText(wizardPath));
                wizardState = doc.RootElement.Clone();
                wizardExists = true;
            }
        }
        catch
        {
            wizardExists = false;
        }

        var ssgPath = SsgPath.ResolveSsgBinary();

        var payload = new
        {
            command = "status",
            ok = true,
            version = AppInfo.Version,
            platform = "win32",
            arch = AppInfo.Arch,
            sigmashakeHome = home,
            ssgBinary = new { path = ssgPath, exists = ssgPath is not null },
            wizard = new { path = wizardPath, exists = wizardExists, state = wizardState },
            engine = EngineFloor.EvaluateLive().Health,
            updateSigning = new
            {
                armed = UpdateManifestSignature.TryParsePublicKey(UpdateSigningKey.PublicKeySpkiHex, out _, out _),
                keyFingerprint = UpdateSigningKey.Fingerprint(),
            },
        };
        Console.WriteLine(JsonSerializer.Serialize(payload, JsonOpts));
    }

    internal static int RunRollback(bool perform)
    {
        var exePath = Environment.ProcessPath ?? "";
        var result = perform
            ? Rollback.Perform(exePath, AppInfo.Version, AppPackage.IsPackaged)
            : Rollback.Check(AppInfo.Version, AppPackage.IsPackaged);
        Console.WriteLine(result.Message);
        return result.ExitCode;
    }

    private static readonly JsonSerializerOptions JsonOpts = new()
    {
        WriteIndented = true,
    };
}
