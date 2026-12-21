using System.Runtime.InteropServices;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Daemon;

internal static class ServeProof
{
    internal const long StartToleranceMs = 1_500;

    internal static Func<int, IReadOnlySet<int>> ListenersOf = ListeningPids;

    internal static Func<int, string?> CmdlineOf = ProcQuery.ProcessCmdline;

    internal static Func<int, long?> StartMsOf = StartMsFromWmi;

    internal static long? StartMsFromWmi(int pid)
    {
        if (ProcQuery.ProcessStartTime(pid) is not { } start) return null;
        return new DateTimeOffset(start.ToUniversalTime(), TimeSpan.Zero).ToUnixTimeMilliseconds();
    }

    internal static bool IsSsgServeCmdline(string? cmdline)
    {
        if (string.IsNullOrWhiteSpace(cmdline)) return false;
        var text = cmdline.TrimStart();
        string program;
        string rest;
        if (text[0] == '"')
        {
            var end = text.IndexOf('"', 1);
            if (end < 0) return false;
            program = text.Substring(1, end - 1);
            rest = text.Substring(end + 1);
        }
        else
        {
            var space = text.IndexOfAny(new[] { ' ', '\t' });
            program = space < 0 ? text : text.Substring(0, space);
            rest = space < 0 ? "" : text.Substring(space);
        }
        var name = Path.GetFileName(program).ToLowerInvariant();
        var isSsg = name == "ssg" || name == "ssg.exe" || (name.StartsWith("ssg-", StringComparison.Ordinal) && name.EndsWith(".exe", StringComparison.Ordinal));
        var args = rest.ToLowerInvariant().Split(new[] { ' ', '\t', '"' }, StringSplitOptions.RemoveEmptyEntries);
        var viaScript = Array.Exists(args, a => a.EndsWith("cli.ts", StringComparison.Ordinal));
        return (isSsg || viaScript) && Array.IndexOf(args, "serve") >= 0;
    }

    internal static string? Refusal(int pid, int? port, long? scanStartMs)
    {
        if (pid <= 1 || pid == Environment.ProcessId)
            return "this pid is not a serve of another process";
        if (port is not { } p)
            return "the port of the claim is not known";

        if (StartMsOf(pid) is not { } before)
            return "the start time of this pid is not readable";
        if (scanStartMs is { } scanned && Math.Abs(before - scanned) > StartToleranceMs)
            return "this pid changed since the scan (pid reuse)";

        if (!SafeListeners(p).Contains(pid))
            return "this pid does not hold the listening socket on the port";
        if (!IsSsgServeCmdline(CmdlineOf(pid)))
            return "the command line of this pid is not readable or is not an ssg serve";

        if (StartMsOf(pid) is not { } after || Math.Abs(after - before) > StartToleranceMs)
            return "this pid changed during the proof (pid reuse)";
        return null;
    }

    internal static string? AdoptRefusal(int? pid, int port, string? ssgPath = null)
    {
        if (pid is not { } id)
            return "the process id is not known, so the identity of the process cannot be checked";
        if (Refusal(id, port, null) is { } why) return why;
        if (OwnedProcessRecord.Contradicts(OwnedProcessRecord.Serve, id))
            return "the start time of this pid differs from the record of this shell (pid reuse)";
        if (ssgPath is null) return null;
        var image = ImagePathOf(id);
        if (image is null || !SamePath(image, ssgPath))
            return "the executable of the process is not the ssg file that this app runs";
        if (SignatureRefusalOf(image) is { } signature)
            return signature;
        return null;
    }

    internal static Func<int?, int, string?, string?> AdoptRefusalOf = AdoptRefusal;

    internal static Func<int, string?> ImagePathOf = QueryImagePath;

    internal static Func<string, string?> SignatureRefusalOf = static path =>
        AuthenticodeVerifier.CheckBundledSsg(path, AppContext.BaseDirectory, Environment.ProcessPath);

    internal static bool SamePath(string a, string b)
    {
        try
        {
            return string.Equals(FinalPath(a), FinalPath(b), StringComparison.OrdinalIgnoreCase);
        }
        catch
        {
            return false;
        }
    }

    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    private static extern uint GetFinalPathNameByHandleW(
        Microsoft.Win32.SafeHandles.SafeFileHandle file, System.Text.StringBuilder path, uint length, uint flags);

    internal static string FinalPath(string path)
    {
        var full = Path.GetFullPath(path);
        try
        {
            using var handle = File.OpenHandle(full, FileMode.Open, FileAccess.Read, FileShare.ReadWrite | FileShare.Delete);
            var name = new System.Text.StringBuilder(512);
            var length = GetFinalPathNameByHandleW(handle, name, (uint)name.Capacity, 0);
            if (length > name.Capacity)
            {
                name = new System.Text.StringBuilder((int)length + 1);
                length = GetFinalPathNameByHandleW(handle, name, (uint)name.Capacity, 0);
            }
            if (length == 0) return full;
            var result = name.ToString();
            if (result.StartsWith("\\\\?\\UNC\\", StringComparison.Ordinal)) return "\\\\" + result.Substring(8);
            return result.StartsWith("\\\\?\\", StringComparison.Ordinal) ? result.Substring(4) : result;
        }
        catch
        {
            return full;
        }
    }

    private const uint ProcessQueryLimitedInformation = 0x1000;

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern IntPtr OpenProcess(uint access, bool inheritHandle, uint pid);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool CloseHandle(IntPtr handle);

    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    private static extern bool QueryFullProcessImageNameW(IntPtr process, uint flags, System.Text.StringBuilder name, ref uint size);

    internal static string? QueryImagePath(int pid)
    {
        if (pid <= 0) return null;
        var handle = OpenProcess(ProcessQueryLimitedInformation, false, (uint)pid);
        if (handle == IntPtr.Zero) return null;
        try
        {
            var name = new System.Text.StringBuilder(1024);
            var size = (uint)name.Capacity;
            return QueryFullProcessImageNameW(handle, 0, name, ref size) ? name.ToString() : null;
        }
        finally
        {
            CloseHandle(handle);
        }
    }

    internal static int OwnerProofAttempts = 60;

    internal static bool HasForeignHolder(int ownerPid, int port)
    {
        var holders = SafeListeners(port);
        return holders.Count > 0 && !holders.Contains(ownerPid);
    }

    internal static int OwnerProofDelayMs = 200;

    internal static Func<int, int, Task<bool>> SpawnOwnerProofOf = SpawnedServeOwnsPortAsync;

    internal static async Task<bool> SpawnedServeOwnsPortAsync(int ownerPid, int port)
    {
        for (var attempt = 0; attempt < OwnerProofAttempts; attempt++)
        {
            var holders = SafeListeners(port);
            if (holders.Contains(ownerPid)) return true;
            if (holders.Count > 0) return false;
            await Task.Delay(OwnerProofDelayMs).ConfigureAwait(false);
        }
        return false;
    }

    internal static IReadOnlySet<int> Holders(int port) => SafeListeners(port);

    private static IReadOnlySet<int> SafeListeners(int port)
    {
        try
        {
            return ListenersOf(port);
        }
        catch
        {
            return new HashSet<int>();
        }
    }

    private const int AfInet = 2;
    private const int AfInet6 = 23;
    private const int TcpTableOwnerPidListener = 3;
    private const uint ErrorInsufficientBuffer = 122;

    private const int Row4Size = 24;
    private const int Row4AddrOffset = 4;
    private const int Row4PortOffset = 8;
    private const int Row4PidOffset = 20;
    private const int Row6Size = 56;
    private const int Row6AddrOffset = 0;
    private const int Row6PortOffset = 20;
    private const int Row6PidOffset = 52;

    [DllImport("iphlpapi.dll", SetLastError = true)]
    private static extern uint GetExtendedTcpTable(
        IntPtr pTcpTable, ref int pdwSize, bool bOrder, int ulAf, int tableClass, uint reserved);

    internal static IReadOnlySet<int> ListeningPids(int port)
    {
        var pids = new HashSet<int>();
        ReadTable(AfInet, port, pids);
        ReadTable(AfInet6, port, pids);
        return pids;
    }

    internal static bool IsLoopbackOrAnyAddress(ReadOnlySpan<byte> address)
    {
        if (address.Length == 4)
            return (address[0] == 127 && address[1] == 0 && address[2] == 0 && address[3] == 1)
                || (address[0] == 0 && address[1] == 0 && address[2] == 0 && address[3] == 0);
        if (address.Length != 16) return false;
        var firstTen = true;
        for (var i = 0; i < 10; i++) firstTen &= address[i] == 0;
        if (!firstTen) return false;
        var rest = address.Slice(10);
        var allZero = true;
        for (var i = 0; i < 6; i++) allZero &= rest[i] == 0;
        if (allZero) return true;
        return rest[0] == 0xff && rest[1] == 0xff && rest[2] == 127 && rest[3] == 0 && rest[4] == 0 && rest[5] == 1;
    }

    internal static void ParseTable(ReadOnlySpan<byte> table, bool ipv6, int port, HashSet<int> pids)
    {
        var rowSize = ipv6 ? Row6Size : Row4Size;
        var addrOffset = ipv6 ? Row6AddrOffset : Row4AddrOffset;
        var addrLength = ipv6 ? 16 : 4;
        var portOffset = ipv6 ? Row6PortOffset : Row4PortOffset;
        var pidOffset = ipv6 ? Row6PidOffset : Row4PidOffset;
        if (table.Length < sizeof(int)) return;
        var count = System.Buffers.Binary.BinaryPrimitives.ReadInt32LittleEndian(table);
        for (var i = 0; i < count; i++)
        {
            var start = sizeof(int) + i * rowSize;
            if (start + rowSize > table.Length) return;
            var row = table.Slice(start, rowSize);
            var raw = (ushort)System.Buffers.Binary.BinaryPrimitives.ReadInt32LittleEndian(row.Slice(portOffset));
            var localPort = (ushort)((raw >> 8) | (raw << 8));
            if (localPort != port) continue;
            if (!IsLoopbackOrAnyAddress(row.Slice(addrOffset, addrLength))) continue;
            pids.Add(System.Buffers.Binary.BinaryPrimitives.ReadInt32LittleEndian(row.Slice(pidOffset)));
        }
    }

    private static void ReadTable(int family, int port, HashSet<int> pids)
    {
        var size = 0;
        var buffer = IntPtr.Zero;
        try
        {
            var read = false;
            for (var attempt = 0; attempt < 5 && !read; attempt++)
            {
                var rc = GetExtendedTcpTable(buffer, ref size, false, family, TcpTableOwnerPidListener, 0);
                if (rc == 0)
                {
                    read = buffer != IntPtr.Zero;
                    if (!read) return;
                    continue;
                }
                if (rc != ErrorInsufficientBuffer)
                    throw new InvalidOperationException($"GetExtendedTcpTable failed, error {rc}");
                if (buffer != IntPtr.Zero) Marshal.FreeHGlobal(buffer);
                buffer = Marshal.AllocHGlobal(size);
            }
            if (!read) throw new InvalidOperationException("the TCP table kept growing");
            var bytes = new byte[size];
            Marshal.Copy(buffer, bytes, 0, size);
            ParseTable(bytes, family == AfInet6, port, pids);
        }
        finally
        {
            if (buffer != IntPtr.Zero) Marshal.FreeHGlobal(buffer);
        }
    }
}
