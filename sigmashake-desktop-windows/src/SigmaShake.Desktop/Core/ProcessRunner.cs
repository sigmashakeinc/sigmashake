using System.Diagnostics;
using System.Text;

namespace SigmaShake.Desktop.Core;

public sealed record SpawnResult(bool Ok, Process? Child, FormattedSpawnError? Error);

public sealed record CaptureResult(bool Ok, int? Code, string Out, string? SpawnError);

public static class ProcessRunner
{
    public static SpawnResult Spawn(
        string exe,
        IEnumerable<string> args,
        IDictionary<string, string>? env,
        string? cwd,
        string label)
    {
        var psi = new ProcessStartInfo
        {
            FileName = exe,
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
        };

        foreach (string arg in args)
        {
            psi.ArgumentList.Add(arg);
        }

        if (env is not null)
        {
            psi.Environment.Clear();
            foreach (KeyValuePair<string, string> kv in env)
            {
                psi.Environment[kv.Key] = kv.Value;
            }
        }

        if (cwd is not null)
        {
            psi.WorkingDirectory = cwd;
        }

        try
        {
            Process? child = Process.Start(psi);
            if (child is null)
            {
                return new SpawnResult(
                    false,
                    null,
                    SpawnDiagnostics.Format(label, exe, new InvalidOperationException("Process.Start returned null")));
            }

            return new SpawnResult(true, child, null);
        }
        catch (Exception e)
        {
            return new SpawnResult(false, null, SpawnDiagnostics.Format(label, exe, e));
        }
    }

    public static async Task<CaptureResult> CaptureAsync(
        string exe,
        IReadOnlyList<string> args,
        string? cwd,
        string label,
        int timeoutMs = 0)
    {
        var psi = new ProcessStartInfo
        {
            FileName = exe,
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
        };

        for (int i = 0; i < args.Count; i++)
        {
            psi.ArgumentList.Add(args[i]);
        }

        if (cwd is not null)
        {
            psi.WorkingDirectory = cwd;
        }

        Process proc;
        try
        {
            Process? started = Process.Start(psi);
            if (started is null)
            {
                FormattedSpawnError nul = SpawnDiagnostics.Format(
                    label, exe, new InvalidOperationException("Process.Start returned null"));
                return new CaptureResult(false, null, "", nul.Summary);
            }
            proc = started;
        }
        catch (Exception e)
        {
            FormattedSpawnError err = SpawnDiagnostics.Format(label, exe, e);
            return new CaptureResult(false, null, "", err.Summary);
        }

        var output = new StringBuilder();
        var sync = new object();

        void Append(string? line)
        {
            if (line is null)
            {
                return;
            }
            lock (sync)
            {
                output.Append(line).Append('\n');
            }
        }

        proc.OutputDataReceived += (_, e) => Append(e.Data);
        proc.ErrorDataReceived += (_, e) => Append(e.Data);
        proc.BeginOutputReadLine();
        proc.BeginErrorReadLine();

        bool exited;
        try
        {
            if (timeoutMs > 0)
            {
                using var cts = new CancellationTokenSource(timeoutMs);
                try
                {
                    await proc.WaitForExitAsync(cts.Token).ConfigureAwait(false);
                    exited = true;
                }
                catch (OperationCanceledException)
                {
                    exited = false;
                }
            }
            else
            {
                await proc.WaitForExitAsync().ConfigureAwait(false);
                exited = true;
            }
        }
        catch (Exception e)
        {
            FormattedSpawnError err = SpawnDiagnostics.Format(label, exe, e);
            TryKill(proc);
            return new CaptureResult(false, null, output.ToString(), err.Summary);
        }

        if (!exited)
        {
            TryKill(proc);
            return new CaptureResult(false, null, output.ToString(), $"{label} timed out after {timeoutMs}ms");
        }

        int code = proc.ExitCode;
        string combined = output.ToString();
        proc.Dispose();
        return new CaptureResult(true, code, combined, null);
    }

    private static void TryKill(Process proc)
    {
        try
        {
            proc.Kill(entireProcessTree: true);
        }
        catch
        {
        }
        finally
        {
            try
            {
                proc.Dispose();
            }
            catch
            {
            }
        }
    }
}
