using System;
using System.ComponentModel;
using System.IO;
using System.Runtime.InteropServices;
using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class SpawnDiagnosticsTests
{
    private const int ERROR_FILE_NOT_FOUND = 2;
    private const int ERROR_PATH_NOT_FOUND = 3;
    private const int ERROR_ACCESS_DENIED = 5;
    private const int ERROR_WRONG_ARCH_PE = 216;

    private sealed class ValidPeFile : IDisposable
    {
        public string Dir { get; }
        public string Path { get; }

        public ValidPeFile(string name = "ssg.exe")
        {
            Dir = TestEnv.NewTempDir("spawndiag");
            Path = System.IO.Path.Combine(Dir, name);
            File.WriteAllBytes(Path, new byte[] { 0x4d, 0x5a, 0x90, 0x00, 0x03, 0x00 });
        }

        public void Dispose() => TestEnv.TryDeleteDir(Dir);
    }

    private static string MissingPath()
        => System.IO.Path.Combine(Path.GetTempPath(), $"ssd-missing-{Guid.NewGuid():N}", "ssg.exe");

    private static Win32Exception W32(int code, string? message = null)
        => message is null ? new Win32Exception(code) : new Win32Exception(code, message);

    [Fact]
    public void FormattedSpawnError_ExposesSummaryAndDetail()
    {
        var e = new FormattedSpawnError("sum", "det");
        Assert.Equal("sum", e.Summary);
        Assert.Equal("det", e.Detail);
    }

    [Fact]
    public void FormattedSpawnError_ValueEquality()
    {
        Assert.Equal(new FormattedSpawnError("a", "b"), new FormattedSpawnError("a", "b"));
        Assert.NotEqual(new FormattedSpawnError("a", "b"), new FormattedSpawnError("a", "c"));
    }

    [Fact]
    public void Format_MissingExecutable_HintsQuarantine_AndPreflightFailSummary()
    {
        string exe = MissingPath();
        var result = SpawnDiagnostics.Format("daemon", exe, W32(ERROR_ACCESS_DENIED));

        Assert.Equal($"daemon failed: missing ({exe})", result.Summary);
        Assert.Contains("preflight=fail reason=missing", result.Detail);
        Assert.Contains("does not exist", result.Detail);
        Assert.Contains("antivirus", result.Detail);
        Assert.Contains("hint=", result.Detail);
        Assert.DoesNotContain("ERROR_ACCESS_DENIED:", result.Detail);
        Assert.Contains("label=daemon", result.Detail);
        Assert.Contains("path=" + exe, result.Detail);
    }

    [Fact]
    public void Format_DirectoryAsExecutable_HintsIsDirectory()
    {
        string dir = TestEnv.NewTempDir("spawndiag-dir");
        try
        {
            var result = SpawnDiagnostics.Format("serve", dir, W32(ERROR_FILE_NOT_FOUND));

            Assert.Equal($"serve failed: is-directory ({dir})", result.Summary);
            Assert.Contains("preflight=fail reason=is-directory", result.Detail);
            Assert.Contains("is a directory, not an executable", result.Detail);
        }
        finally
        {
            TestEnv.TryDeleteDir(dir);
        }
    }

    [Fact]
    public void Format_EmptyFile_HintsEmptyStub()
    {
        string dir = TestEnv.NewTempDir("spawndiag-empty");
        try
        {
            string exe = Path.Combine(dir, "ssg.exe");
            File.WriteAllBytes(exe, Array.Empty<byte>());

            var result = SpawnDiagnostics.Format("daemon", exe, W32(ERROR_FILE_NOT_FOUND));

            Assert.Equal($"daemon failed: empty ({exe})", result.Summary);
            Assert.Contains("preflight=fail reason=empty", result.Detail);
            Assert.Contains("0 bytes", result.Detail);
            Assert.Contains("empty stub", result.Detail);
        }
        finally
        {
            TestEnv.TryDeleteDir(dir);
        }
    }

    [Fact]
    public void Format_NonPeFile_HintsCorruptedPe_AndIncludesHexHead()
    {
        string dir = TestEnv.NewTempDir("spawndiag-nonpe");
        try
        {
            string exe = Path.Combine(dir, "ssg.exe");
            File.WriteAllBytes(exe, new byte[] { 0x7f, 0x45, 0x4c, 0x46 });

            var result = SpawnDiagnostics.Format("daemon", exe, new Exception("boom"));

            Assert.Equal($"daemon failed: not-pe-on-windows ({exe})", result.Summary);
            Assert.Contains("preflight=fail reason=not-pe-on-windows", result.Detail);
            Assert.Contains("not a valid PE executable", result.Detail);
            Assert.Contains("7f45", result.Detail);
            Assert.Contains("4d5a", result.Detail);
        }
        finally
        {
            TestEnv.TryDeleteDir(dir);
        }
    }

    [Fact]
    public void Format_SingleByteFile_NotEnoughForPeCheck_TreatedAsOk()
    {
        string dir = TestEnv.NewTempDir("spawndiag-onebyte");
        try
        {
            string exe = Path.Combine(dir, "ssg.exe");
            File.WriteAllBytes(exe, new byte[] { 0x4d });

            var result = SpawnDiagnostics.Format("daemon", exe, W32(ERROR_ACCESS_DENIED));

            Assert.Equal($"daemon failed: Win32 error {ERROR_ACCESS_DENIED} ({exe})", result.Summary);
            Assert.Contains("preflight=ok", result.Detail);
            Assert.Contains("ERROR_ACCESS_DENIED:", result.Detail);
        }
        finally
        {
            TestEnv.TryDeleteDir(dir);
        }
    }

    [Theory]
    [InlineData(ERROR_FILE_NOT_FOUND)]
    [InlineData(ERROR_PATH_NOT_FOUND)]
    public void Format_FileOrPathNotFoundCode_HintsDefenderQuarantine(int code)
    {
        using var pe = new ValidPeFile();
        var result = SpawnDiagnostics.Format("daemon", pe.Path, W32(code));

        Assert.Equal($"daemon failed: Win32 error {code} ({pe.Path})", result.Summary);
        Assert.Contains("preflight=ok", result.Detail);
        Assert.Contains("ERROR_FILE_NOT_FOUND:", result.Detail);
        Assert.Contains("Windows Defender", result.Detail);
        Assert.Contains("quarantine", result.Detail);
        Assert.Contains("Defender exclusions", result.Detail);
        Assert.Contains($"code={code}", result.Detail);
    }

    [Fact]
    public void Format_AccessDeniedCode_HintsAppLockerWdac()
    {
        using var pe = new ValidPeFile();
        var result = SpawnDiagnostics.Format("serve", pe.Path, W32(ERROR_ACCESS_DENIED));

        Assert.Equal($"serve failed: Win32 error {ERROR_ACCESS_DENIED} ({pe.Path})", result.Summary);
        Assert.Contains("ERROR_ACCESS_DENIED:", result.Detail);
        Assert.Contains("AppLocker", result.Detail);
        Assert.Contains("WDAC", result.Detail);
        Assert.Contains("execution policy", result.Detail);
    }

    [Fact]
    public void Format_UnknownWin32Code_FallsBackToGenericAntivirusHint()
    {
        using var pe = new ValidPeFile();
        var result = SpawnDiagnostics.Format("daemon", pe.Path, W32(ERROR_WRONG_ARCH_PE));

        Assert.Equal($"daemon failed: Win32 error {ERROR_WRONG_ARCH_PE} ({pe.Path})", result.Summary);
        Assert.Contains("preflight=ok", result.Detail);
        Assert.Contains("The OS could not launch", result.Detail);
        Assert.Contains("antivirus", result.Detail);
        Assert.DoesNotContain("ERROR_FILE_NOT_FOUND:", result.Detail);
        Assert.DoesNotContain("ERROR_ACCESS_DENIED:", result.Detail);
    }

    [Fact]
    public void Format_PlainException_NoWin32Code_UsesExceptionTypeSummary_AndGenericHint()
    {
        using var pe = new ValidPeFile();
        var result = SpawnDiagnostics.Format("daemon", pe.Path, new InvalidOperationException("nope"));

        Assert.Equal($"daemon failed: InvalidOperationException ({pe.Path})", result.Summary);
        Assert.Contains("preflight=ok", result.Detail);
        Assert.Contains("code=<none>", result.Detail);
        Assert.Contains("exception=InvalidOperationException", result.Detail);
        Assert.Contains("message=nope", result.Detail);
        Assert.Contains("The OS could not launch", result.Detail);
    }

    [Fact]
    public void Format_NestedWin32Exception_CodeExtractedFromInner()
    {
        using var pe = new ValidPeFile();
        var outer = new InvalidOperationException("wrapper", W32(ERROR_ACCESS_DENIED));
        var result = SpawnDiagnostics.Format("daemon", pe.Path, outer);

        Assert.Equal($"daemon failed: Win32 error {ERROR_ACCESS_DENIED} ({pe.Path})", result.Summary);
        Assert.Contains("ERROR_ACCESS_DENIED:", result.Detail);
        Assert.Contains("exception=InvalidOperationException", result.Detail);
    }

    [Fact]
    public void Format_ExternalExceptionWithErrorCode_IsTreatedAsWin32Code()
    {
        using var pe = new ValidPeFile();
        var ee = new ExternalException("com failure", ERROR_FILE_NOT_FOUND);
        var result = SpawnDiagnostics.Format("daemon", pe.Path, ee);

        Assert.Equal($"daemon failed: Win32 error {ERROR_FILE_NOT_FOUND} ({pe.Path})", result.Summary);
        Assert.Contains("ERROR_FILE_NOT_FOUND:", result.Detail);
    }

    [Fact]
    public void Format_ExternalExceptionWithZeroErrorCode_IsIgnored_FallsToNone()
    {
        using var pe = new ValidPeFile();
        var ee = new ZeroCodeExternalException("no code here");
        var result = SpawnDiagnostics.Format("daemon", pe.Path, ee);

        Assert.Equal($"daemon failed: ZeroCodeExternalException ({pe.Path})", result.Summary);
        Assert.Contains("code=<none>", result.Detail);
    }

    private sealed class ZeroCodeExternalException : ExternalException
    {
        public ZeroCodeExternalException(string message) : base(message, 0) { }
    }

    [Fact]
    public void Format_Win32CodeZero_StillCarriesCodeAndRoutesToZeroBranch()
    {
        using var pe = new ValidPeFile();
        var result = SpawnDiagnostics.Format("daemon", pe.Path, W32(0));

        Assert.Equal($"daemon failed: Win32 error 0 ({pe.Path})", result.Summary);
        Assert.Contains("code=0", result.Detail);
        Assert.Contains("The OS could not launch", result.Detail);
    }

    [Fact]
    public void Format_TrimsExceptionMessage()
    {
        using var pe = new ValidPeFile();
        var result = SpawnDiagnostics.Format("daemon", pe.Path, new Exception("  spaced message  "));

        Assert.Contains("message=spaced message\n", result.Detail);
    }

    [Fact]
    public void Format_DetailEchoesLabelPathExceptionAndHint_InOrder()
    {
        using var pe = new ValidPeFile();
        var result = SpawnDiagnostics.Format("my-label", pe.Path, W32(ERROR_ACCESS_DENIED, "denied!"));

        string d = result.Detail;
        int labelIdx = d.IndexOf("spawn-error label=my-label", StringComparison.Ordinal);
        int pathIdx = d.IndexOf("path=" + pe.Path, StringComparison.Ordinal);
        int codeIdx = d.IndexOf("code=" + ERROR_ACCESS_DENIED, StringComparison.Ordinal);
        int msgIdx = d.IndexOf("message=denied!", StringComparison.Ordinal);
        int preflightIdx = d.IndexOf("preflight=ok", StringComparison.Ordinal);
        int hintIdx = d.IndexOf("hint=", StringComparison.Ordinal);

        Assert.True(labelIdx >= 0);
        Assert.True(pathIdx > labelIdx);
        Assert.True(codeIdx > pathIdx);
        Assert.True(msgIdx > codeIdx);
        Assert.True(preflightIdx > msgIdx);
        Assert.True(hintIdx > preflightIdx);
        Assert.Contains("exception=Win32Exception", d);
    }

    [Fact]
    public void Format_HeadReadFailed_WhenPathLockedAsDirectoryStream()
    {
        string dir = TestEnv.NewTempDir("spawndiag-locked");
        try
        {
            string exe = Path.Combine(dir, "ssg.exe");
            File.WriteAllBytes(exe, new byte[] { 0x4d, 0x5a, 0x00, 0x00 });

            using (var hold = new FileStream(exe, FileMode.Open, FileAccess.Read, FileShare.None))
            {
                var result = SpawnDiagnostics.Format("daemon", exe, new Exception("boom"));

                Assert.Equal($"daemon failed: head-read-failed ({exe})", result.Summary);
                Assert.Contains("preflight=fail reason=head-read-failed", result.Detail);
                Assert.Contains("concurrent antivirus scan or file lock", result.Detail);
            }
        }
        finally
        {
            TestEnv.TryDeleteDir(dir);
        }
    }
}
