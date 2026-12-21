using System.Runtime.CompilerServices;
using System.Threading;

namespace SigmaShake.Desktop.Tests;

internal static class TestAssemblyInit
{
    private const int MinPoolThreads = 64;

    [ModuleInitializer]
    internal static void Init()
    {
        ThreadPool.GetMinThreads(out var worker, out var io);
        ThreadPool.SetMinThreads(System.Math.Max(worker, MinPoolThreads), System.Math.Max(io, MinPoolThreads));
        Ui.ToastNotifier.Backend = new NoToastBackend();
        ShippedAdoptRefusalOf = Daemon.ServeProof.AdoptRefusalOf;
        ShippedSpawnOwnerProofOf = Daemon.ServeProof.SpawnOwnerProofOf;
        ShippedListenersOf = Daemon.ServeProof.ListenersOf;
        Daemon.ServeProof.AdoptRefusalOf = (_, _, _) => null;
        Daemon.ServeProof.SpawnOwnerProofOf = (_, _) => System.Threading.Tasks.Task.FromResult(true);
        Daemon.ServeProof.ListenersOf = _ => new System.Collections.Generic.HashSet<int>();
        RouteLogToProcessTempHome();
    }

    internal static System.Func<int, System.Collections.Generic.IReadOnlySet<int>>? ShippedListenersOf { get; private set; }

    internal static System.Func<int?, int, string?, string?>? ShippedAdoptRefusalOf { get; private set; }

    internal static System.Func<int, int, System.Threading.Tasks.Task<bool>>? ShippedSpawnOwnerProofOf { get; private set; }

    private static void RouteLogToProcessTempHome()
    {
        string home = System.IO.Path.Combine(
            System.IO.Path.GetTempPath(),
            $"ssd-test-proc-{System.Guid.NewGuid():N}");
        System.IO.Directory.CreateDirectory(home);
        System.Environment.SetEnvironmentVariable("SIGMASHAKE_HOME", home);
        System.AppDomain.CurrentDomain.ProcessExit += (_, _) => TestEnv.TryDeleteDir(home);
    }

    private sealed class NoToastBackend : Ui.IToastBackend
    {
        public Ui.ToastResult Show(string toastXml, System.Action activated) => Ui.ToastResult.Failed;
    }
}
