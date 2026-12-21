using System.Runtime.InteropServices;

namespace SigmaShake.Desktop.Daemon;

public sealed class JobObject
{
    private const int JobObjectExtendedLimitInformation = 9;
    private const uint JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE = 0x2000;
    private const uint PROCESS_ASSIGN_ACCESS = 0x0101;

    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    private static extern IntPtr CreateJobObjectW(IntPtr lpJobAttributes, string? lpName);

    [DllImport("kernel32.dll", SetLastError = true)]
    [return: MarshalAs(UnmanagedType.Bool)]
    private static extern bool SetInformationJobObject(
        IntPtr hJob,
        int JobObjectInformationClass,
        IntPtr lpJobObjectInformation,
        uint cbJobObjectInformationLength);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern IntPtr OpenProcess(uint dwDesiredAccess, bool bInheritHandle, uint dwProcessId);

    [DllImport("kernel32.dll", SetLastError = true)]
    [return: MarshalAs(UnmanagedType.Bool)]
    private static extern bool AssignProcessToJobObject(IntPtr hJob, IntPtr hProcess);

    [DllImport("kernel32.dll", SetLastError = true)]
    [return: MarshalAs(UnmanagedType.Bool)]
    private static extern bool CloseHandle(IntPtr hObject);

    [StructLayout(LayoutKind.Sequential)]
    private struct JOBOBJECT_BASIC_LIMIT_INFORMATION
    {
        public long PerProcessUserTimeLimit;
        public long PerJobUserTimeLimit;
        public uint LimitFlags;
        public UIntPtr MinimumWorkingSetSize;
        public UIntPtr MaximumWorkingSetSize;
        public uint ActiveProcessLimit;
        public UIntPtr Affinity;
        public uint PriorityClass;
        public uint SchedulingClass;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct IO_COUNTERS
    {
        public ulong ReadOperationCount;
        public ulong WriteOperationCount;
        public ulong OtherOperationCount;
        public ulong ReadTransferCount;
        public ulong WriteTransferCount;
        public ulong OtherTransferCount;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct JOBOBJECT_EXTENDED_LIMIT_INFORMATION
    {
        public JOBOBJECT_BASIC_LIMIT_INFORMATION BasicLimitInformation;
        public IO_COUNTERS IoInfo;
        public UIntPtr ProcessMemoryLimit;
        public UIntPtr JobMemoryLimit;
        public UIntPtr PeakProcessMemoryUsed;
        public UIntPtr PeakJobMemoryUsed;
    }

    private static IntPtr _jobHandle = IntPtr.Zero;
    private static bool _attempted;
    private static readonly object _lock = new();

    private static bool EnsureJob()
    {
        lock (_lock)
        {
            if (_jobHandle != IntPtr.Zero) return true;
            if (_attempted) return false;
            _attempted = true;
            try
            {
                IntPtr handle = CreateJob(kill: true);
                if (handle == IntPtr.Zero) return false;
                _jobHandle = handle;
                return true;
            }
            catch
            {
                return false;
            }
        }
    }

    internal static IntPtr CreateJob(bool kill)
    {
        IntPtr handle = CreateJobObjectW(IntPtr.Zero, null);
        if (handle == IntPtr.Zero) return IntPtr.Zero;
        if (SetLimit(handle, kill)) return handle;
        CloseHandle(handle);
        return IntPtr.Zero;
    }

    internal static bool SetLimit(IntPtr job, bool kill)
    {
        var info = new JOBOBJECT_EXTENDED_LIMIT_INFORMATION();
        info.BasicLimitInformation.LimitFlags = kill ? JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE : 0;

        int size = Marshal.SizeOf<JOBOBJECT_EXTENDED_LIMIT_INFORMATION>();
        IntPtr ptr = Marshal.AllocHGlobal(size);
        try
        {
            Marshal.StructureToPtr(info, ptr, false);
            return SetInformationJobObject(job, JobObjectExtendedLimitInformation, ptr, (uint)size);
        }
        finally
        {
            Marshal.FreeHGlobal(ptr);
        }
    }

    internal static bool AssignPid(IntPtr job, int pid)
    {
        IntPtr hProc = OpenProcess(PROCESS_ASSIGN_ACCESS, false, (uint)pid);
        if (hProc == IntPtr.Zero) return false;
        try
        {
            return AssignProcessToJobObject(job, hProc);
        }
        finally
        {
            CloseHandle(hProc);
        }
    }

    internal static void CloseJob(IntPtr job) => CloseHandle(job);

    public static bool SetKillOnClose(bool kill)
    {
        if (!EnsureJob()) return !kill;
        lock (_lock)
        {
            return SetLimit(_jobHandle, kill);
        }
    }

    public static bool SuperviseChild(int? pid)
    {
        if (pid is null) return true;
        if (!EnsureJob() || _jobHandle == IntPtr.Zero) return false;
        try
        {
            return AssignPid(_jobHandle, pid.Value);
        }
        catch
        {
            return false;
        }
    }

    internal static readonly AlwaysKillJob ChildDaemons = new(CreateJob, AssignPid);

    public static bool SuperviseChildDaemon(int? pid) => ChildDaemons.Supervise(pid);
}

internal sealed class AlwaysKillJob
{
    private readonly Func<bool, IntPtr> _create;
    private readonly Func<IntPtr, int, bool> _assign;
    private readonly object _lock = new();
    private IntPtr _handle = IntPtr.Zero;
    private bool _attempted;

    internal AlwaysKillJob(Func<bool, IntPtr> create, Func<IntPtr, int, bool> assign)
    {
        _create = create;
        _assign = assign;
    }

    internal IntPtr Handle
    {
        get
        {
            lock (_lock) return _handle;
        }
    }

    private bool Ensure()
    {
        lock (_lock)
        {
            if (_handle != IntPtr.Zero) return true;
            if (_attempted) return false;
            _attempted = true;
            try
            {
                var handle = _create(true);
                if (handle == IntPtr.Zero) return false;
                _handle = handle;
                return true;
            }
            catch
            {
                return false;
            }
        }
    }

    internal bool Supervise(int? pid)
    {
        if (pid is null) return true;
        if (!Ensure()) return false;
        try
        {
            return _assign(Handle, pid.Value);
        }
        catch
        {
            return false;
        }
    }
}
