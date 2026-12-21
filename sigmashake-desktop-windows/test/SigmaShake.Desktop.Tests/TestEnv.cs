using System;
using System.Collections.Generic;
using System.IO;
using System.Threading;
using System.Threading.Tasks;

namespace SigmaShake.Desktop.Tests;

internal sealed class EnvGateLease : IAsyncDisposable
{
    private readonly ManualResetEventSlim _release = new(false);
    private readonly TaskCompletionSource _acquired = new(TaskCreationOptions.RunContinuationsAsynchronously);
    private const int Pending = 0;
    private const int Taken = 1;
    private const int Abandoned = 2;

    private int _held;
    private int _state;

    private int _active;

    private readonly object _gate;
    private readonly TimeSpan _disposeWait;

    public EnvGateLease(bool owns, object? gate = null, TimeSpan? disposeWait = null)
    {
        Owns = owns;
        _gate = gate ?? TestEnv.EnvGate;
        _disposeWait = disposeWait ?? TimeSpan.FromSeconds(4);
    }

    public bool Owns { get; }

    public bool Held => Volatile.Read(ref _held) != 0;

    internal bool TryEnter()
    {
        Interlocked.Increment(ref _active);
        if (Held) return true;
        Interlocked.Decrement(ref _active);
        return false;
    }

    internal void Exit() => Interlocked.Decrement(ref _active);

    internal async Task<EnvGateLease> AcquireAsync()
    {
        if (!Owns) return this;
        var owner = new Thread(() =>
        {
            lock (_gate)
            {
                Volatile.Write(ref _held, 1);
                if (Interlocked.CompareExchange(ref _state, Taken, Pending) == Pending)
                {
                    _acquired.SetResult();
                    _release.Wait();
                }
                else
                {
                    Volatile.Write(ref _held, 0);
                    _acquired.TrySetCanceled();
                }
            }
            _release.Dispose();
        })
        {
            IsBackground = true,
            Name = "EnvGate-owner",
        };
        owner.Start();
        await _acquired.Task.ConfigureAwait(false);
        return this;
    }

    internal async Task<EnvGateLease> AcquireAsync(TimeSpan timeout)
    {
        try
        {
            return await AcquireAsync().WaitAsync(timeout).ConfigureAwait(false);
        }
        catch (TimeoutException)
        {
            if (Owns && Interlocked.CompareExchange(ref _state, Abandoned, Pending) != Pending)
            {
                await DisposeAsync().ConfigureAwait(false);
            }
            throw;
        }
    }

    internal int Releases;

    public ValueTask DisposeAsync()
    {
        if (!Owns || Interlocked.Exchange(ref _held, 0) == 0) return default;

        var done = SpinWait.SpinUntil(() => Volatile.Read(ref _active) == 0, _disposeWait);
        Interlocked.Increment(ref Releases);
        _release.Set();
        if (!done)
        {
            throw new InvalidOperationException(
                $"EnvGateLease dispose: a gate use is still running after {_disposeWait.TotalSeconds:0.###} s. "
                + "A test leaked a use of the env gate. The gate is released now, so the next test can overlap with that use.");
        }
        return default;
    }
}

internal static class TestEnv
{
    public static readonly object EnvGate = new();

    private static readonly AsyncLocal<EnvGateLease?> FlowLease = new();

    internal static bool FlowHoldsGate => FlowLease.Value is { Held: true };

    public static Task<EnvGateLease> AcquireEnvGateAsync()
    {
        var lease = new EnvGateLease(owns: !FlowHoldsGate);
        if (lease.Owns) FlowLease.Value = lease;
        return lease.AcquireAsync();
    }

    internal static void WithGate(Action body)
    {
        if (FlowLease.Value is { } lease && lease.TryEnter())
        {
            try
            {
                body();
            }
            finally
            {
                lease.Exit();
            }
            return;
        }
        lock (EnvGate) body();
    }

    internal static IDisposable EnterGate()
    {
        if (FlowLease.Value is { } lease && lease.TryEnter()) return new LeaseUse(lease);
        Monitor.Enter(EnvGate);
        return new MonitorGate();
    }

    private sealed class LeaseUse : IDisposable
    {
        private readonly EnvGateLease _lease;
        private int _ended;

        public LeaseUse(EnvGateLease lease) => _lease = lease;

        public void Dispose()
        {
            if (Interlocked.Exchange(ref _ended, 1) == 0) _lease.Exit();
        }
    }

    private sealed class MonitorGate : IDisposable
    {
        public void Dispose() => Monitor.Exit(EnvGate);
    }

    public static string NewTempDir(string tag)
    {
        var dir = Path.Combine(
            Path.GetTempPath(),
            $"ssd-test-{tag}-{Guid.NewGuid():N}");
        Directory.CreateDirectory(dir);
        return dir;
    }

    public static string ReadAllTextShared(string path)
    {
        using var fs = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite | FileShare.Delete);
        using var reader = new StreamReader(fs);
        return reader.ReadToEnd();
    }

    public static string[] ReadAllLinesShared(string path)
    {
        var lines = new List<string>();
        using var fs = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite | FileShare.Delete);
        using var reader = new StreamReader(fs);
        string? line;
        while ((line = reader.ReadLine()) != null)
        {
            lines.Add(line);
        }
        return lines.ToArray();
    }

    public static void WriteAllTextShared(string path, string text)
    {
        using var fs = new FileStream(path, FileMode.Create, FileAccess.Write, FileShare.ReadWrite | FileShare.Delete);
        using var writer = new StreamWriter(fs);
        writer.Write(text);
    }

    public static void TryDeleteDir(string dir)
    {
        try
        {
            if (Directory.Exists(dir)) Directory.Delete(dir, recursive: true);
        }
        catch
        {
        }
    }

    public static byte[] BuildPe(
        ushort optionalMagic,
        ushort subsystem,
        int peOffset = 0x80,
        uint certTableSize = 0,
        uint certTableFileOffset = 0x200,
        bool includeCertDirectory = false)
    {
        int optionalHeaderOffset = peOffset + 4 + 20;
        int subsystemOffset = optionalHeaderOffset + 68;
        int minLen = subsystemOffset + 2;
        bool writeCertDir = includeCertDirectory || certTableSize > 0;
        if (writeCertDir)
        {
            int dataDirEnd = optionalHeaderOffset + (optionalMagic == 0x20b ? 112 : 96) + (5 * 8);
            if (dataDirEnd > minLen) minLen = dataDirEnd;
        }
        var b = new byte[minLen];

        b[0] = 0x4d;
        b[1] = 0x5a;

        WriteU32(b, 0x3C, (uint)peOffset);

        b[peOffset] = 0x50;
        b[peOffset + 1] = 0x45;
        b[peOffset + 2] = 0x00;
        b[peOffset + 3] = 0x00;

        WriteU16(b, optionalHeaderOffset, optionalMagic);
        WriteU16(b, subsystemOffset, subsystem);

        if (writeCertDir)
        {
            int nRvaOff = optionalHeaderOffset + (optionalMagic == 0x20b ? 108 : 92);
            int certDirOff = optionalHeaderOffset + (optionalMagic == 0x20b ? 112 : 96) + (4 * 8);
            WriteU32(b, nRvaOff, 16);
            WriteU32(b, certDirOff, certTableFileOffset);
            WriteU32(b, certDirOff + 4, certTableSize);
        }
        return b;
    }

    private static void WriteU16(byte[] b, int off, ushort v)
    {
        b[off] = (byte)(v & 0xff);
        b[off + 1] = (byte)((v >> 8) & 0xff);
    }

    private static void WriteU32(byte[] b, int off, uint v)
    {
        b[off] = (byte)(v & 0xff);
        b[off + 1] = (byte)((v >> 8) & 0xff);
        b[off + 2] = (byte)((v >> 16) & 0xff);
        b[off + 3] = (byte)((v >> 24) & 0xff);
    }
}

internal sealed class EnvScope : IDisposable
{
    private readonly Dictionary<string, string?> _saved = new(StringComparer.OrdinalIgnoreCase);

    public EnvScope(params string[] names)
    {
        TestEnv.WithGate(() =>
        {
            foreach (var name in names)
            {
                if (!_saved.ContainsKey(name))
                {
                    _saved[name] = Environment.GetEnvironmentVariable(name);
                }
            }
        });
    }

    public void Set(string name, string? value)
    {
        if (!_saved.ContainsKey(name))
        {
            _saved[name] = Environment.GetEnvironmentVariable(name);
        }
        Environment.SetEnvironmentVariable(name, value);
    }

    public void Dispose()
    {
        TestEnv.WithGate(() =>
        {
            foreach (var kv in _saved)
            {
                Environment.SetEnvironmentVariable(kv.Key, kv.Value);
            }
        });
    }
}

internal sealed class TempHomeScope : IDisposable
{
    private readonly EnvScope _env;
    public string HomeDir { get; }

    public TempHomeScope(string tag)
    {
        HomeDir = TestEnv.NewTempDir(tag);
        _env = new EnvScope("SIGMASHAKE_HOME", "SIGMASHAKE_DIR");
        _env.Set("SIGMASHAKE_HOME", HomeDir);
        _env.Set("SIGMASHAKE_DIR", null);
    }

    public string Path(string name) => System.IO.Path.Combine(HomeDir, name);

    public void Dispose()
    {
        _env.Dispose();
        TestEnv.TryDeleteDir(HomeDir);
    }
}
