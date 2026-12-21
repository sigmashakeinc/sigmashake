using System.ComponentModel;
using System.Runtime.InteropServices;
using Microsoft.Win32.SafeHandles;

namespace SigmaShake.Desktop.Daemon;

internal interface IKillHandle : IDisposable
{
    int Id { get; }

    void Kill();
}

internal sealed class KillHandle : IKillHandle
{
    private const uint ProcessTerminate = 0x0001;
    private const uint ProcessQueryLimitedInformation = 0x1000;
    private const uint Synchronize = 0x0010_0000;
    private const int ErrorInvalidParameter = 87;
    private const uint WaitObject0 = 0;

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern uint WaitForSingleObject(SafeProcessHandle handle, uint milliseconds);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern IntPtr OpenProcess(uint access, bool inheritHandle, uint pid);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool TerminateProcess(SafeProcessHandle process, uint exitCode);

    private readonly SafeProcessHandle _handle;

    private KillHandle(int id, SafeProcessHandle handle)
    {
        Id = id;
        _handle = handle;
    }

    public int Id { get; }

    internal static KillHandle Open(int pid)
    {
        if (pid <= 0) throw new ArgumentException($"no process with id {pid}", nameof(pid));
        var raw = OpenProcess(ProcessTerminate | ProcessQueryLimitedInformation | Synchronize, false, (uint)pid);
        if (raw == IntPtr.Zero)
        {
            var error = Marshal.GetLastWin32Error();
            if (error == ErrorInvalidParameter) throw new ArgumentException($"no process with id {pid}", nameof(pid));
            throw new Win32Exception(error);
        }
        return new KillHandle(pid, new SafeProcessHandle(raw, ownsHandle: true));
    }

    public void Kill()
    {
        if (TerminateProcess(_handle, 1)) return;
        var error = Marshal.GetLastWin32Error();
        if (WaitForSingleObject(_handle, 0) == WaitObject0) return;
        throw new Win32Exception(error);
    }

    public void Dispose() => _handle.Dispose();
}
