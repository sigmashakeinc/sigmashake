#nullable enable

using System;
using System.Diagnostics;
using System.IO;
using System.Runtime.InteropServices;
using System.Threading;

using SigmaShake.Desktop.Integration;

using Xunit;

namespace SigmaShake.Desktop.Tests;

internal static class ProbeEntry
{
    internal const string Flag = "--shutdown-probe";

    internal static int Main(string[] args)
    {
        if (args.Length != 2 || args[0] != Flag)
        {
            return 0;
        }

        var dir = args[1];
        using var done = new ManualResetEventSlim(false);
        using var signals = ShutdownSignals.Install(source =>
        {
            File.WriteAllText(Path.Combine(dir, "marker"), source);
            done.Set();
        });
        File.WriteAllText(Path.Combine(dir, "ready"), "ready");
        var code = done.Wait(TimeSpan.FromSeconds(20)) ? 0 : 3;

        TerminateProcess(GetCurrentProcess(), (uint)code);
        return code;
    }

    [DllImport("kernel32.dll")]
    private static extern IntPtr GetCurrentProcess();

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool TerminateProcess(IntPtr process, uint exitCode);
}

public sealed class ShutdownSignalProcessTests
{
    private const uint CreateNewProcessGroup = 0x00000200;
    private const uint CtrlBreakEvent = 1;
    private const uint WaitObject0 = 0;

    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    private struct StartupInfo
    {
        public int Cb;
        public string? Reserved;
        public string? Desktop;
        public string? Title;
        public int X, Y, XSize, YSize, XCountChars, YCountChars, FillAttribute, Flags;
        public short ShowWindow, Reserved2;
        public IntPtr Reserved2Ptr, StdInput, StdOutput, StdError;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct ProcessInformation
    {
        public IntPtr Process, Thread;
        public int ProcessId, ThreadId;
    }

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool CreateProcessW(
        string? application, string commandLine, IntPtr processAttributes, IntPtr threadAttributes,
        bool inheritHandles, uint creationFlags, IntPtr environment, string? currentDirectory,
        ref StartupInfo startupInfo, out ProcessInformation processInformation);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool GenerateConsoleCtrlEvent(uint ctrlEvent, uint processGroupId);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool AllocConsole();

    [DllImport("kernel32.dll")]
    private static extern uint GetConsoleProcessList(uint[] processList, uint processCount);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern uint WaitForSingleObject(IntPtr handle, uint milliseconds);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool GetExitCodeProcess(IntPtr process, out uint exitCode);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool TerminateProcess(IntPtr process, uint exitCode);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool CloseHandle(IntPtr handle);

    private static string DotnetHost()
    {
        var runtimeDir = System.Runtime.InteropServices.RuntimeEnvironment.GetRuntimeDirectory();
        var candidate = Path.GetFullPath(Path.Combine(runtimeDir, "..", "..", "..", "dotnet.exe"));
        return File.Exists(candidate) ? candidate : "dotnet";
    }

    private static bool WaitForFile(string path, TimeSpan limit)
    {
        var deadline = Stopwatch.StartNew();
        while (deadline.Elapsed < limit)
        {
            if (File.Exists(path))
            {
                return true;
            }

            Thread.Sleep(20);
        }

        return File.Exists(path);
    }

    [Fact]
    public void CtrlBreak_ReachesTheChild_AndTheGracefulPathRunsBeforeTheProcessExits()
    {
        var dir = TestEnv.NewTempDir("signal-probe");
        var info = default(ProcessInformation);
        try
        {
            if (GetConsoleProcessList(new uint[4], 4) == 0)
            {
                Assert.True(AllocConsole(), "no console could be allocated for the test host");
            }

            var assembly = typeof(ShutdownSignalProcessTests).Assembly.Location;
            var command = $"\"{DotnetHost()}\" \"{assembly}\" {ProbeEntry.Flag} \"{dir}\"";
            var startup = new StartupInfo { Cb = Marshal.SizeOf<StartupInfo>() };

            Assert.True(
                CreateProcessW(null, command, IntPtr.Zero, IntPtr.Zero, false, CreateNewProcessGroup, IntPtr.Zero, null, ref startup, out info),
                $"CreateProcess failed: {Marshal.GetLastWin32Error()}");

            Assert.True(WaitForFile(Path.Combine(dir, "ready"), TimeSpan.FromSeconds(4)), "the child did not install its handlers in time");
            Assert.False(File.Exists(Path.Combine(dir, "marker")), "no signal was sent yet");

            Assert.True(
                GenerateConsoleCtrlEvent(CtrlBreakEvent, (uint)info.ProcessId),
                $"GenerateConsoleCtrlEvent failed: {Marshal.GetLastWin32Error()}");

            Assert.Equal(WaitObject0, WaitForSingleObject(info.Process, 4000));
            Assert.True(GetExitCodeProcess(info.Process, out var exitCode));
            Assert.Equal(0u, exitCode);

            Assert.True(File.Exists(Path.Combine(dir, "marker")), "the graceful callback did not run");
            var source = File.ReadAllText(Path.Combine(dir, "marker"));
            Assert.Equal(ShutdownSignals.SourceBreak, source);
        }
        finally
        {
            if (info.Process != IntPtr.Zero)
            {
                if (WaitForSingleObject(info.Process, 0) != WaitObject0)
                {
                    TerminateProcess(info.Process, 99);
                }

                CloseHandle(info.Process);
                CloseHandle(info.Thread);
            }

            TestEnv.TryDeleteDir(dir);
        }
    }

    [Fact]
    public void ProbeEntry_WithoutTheFlag_ReturnsAtOnce()
    {
        Assert.Equal(0, ProbeEntry.Main(Array.Empty<string>()));
        Assert.Equal(0, ProbeEntry.Main(new[] { "--other", "x" }));
    }
}
