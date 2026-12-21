using System.Diagnostics;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Daemon;

public sealed record DaemonHandles(Process? Daemon, Process? Server, int DashboardPort, bool Adopted);

public sealed class SpawnFailedException : Exception
{
    public string Which { get; }

    public FormattedSpawnError Formatted { get; }

    public SpawnFailedException(string which, FormattedSpawnError formatted)
        : base(formatted.Summary)
    {
        Which = which;
        Formatted = formatted;
    }
}


public sealed class StaleUnreapableException : Exception
{
    public string Which { get; }

    public int? Pid { get; }

    public string Diagnostic { get; }

    public StaleUnreapableException(string which, int? pid, string diagnostic)
        : base(diagnostic)
    {
        Which = which;
        Pid = pid;
        Diagnostic = diagnostic;
    }
}
