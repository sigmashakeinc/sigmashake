using System;
using System.IO;
using System.Text;
using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class PeSubsystemTests
{

    [Fact]
    public void Read_Gui_Pe32_ReturnsGui()
    {
        Assert.Equal(PeSubsystemKind.Gui, PeSubsystem.Read(TestEnv.BuildPe(0x10b, 2)));
    }

    [Fact]
    public void Read_Console_Pe32_ReturnsConsole()
    {
        Assert.Equal(PeSubsystemKind.Console, PeSubsystem.Read(TestEnv.BuildPe(0x10b, 3)));
    }

    [Fact]
    public void Read_Gui_Pe32Plus_ReturnsGui()
    {
        Assert.Equal(PeSubsystemKind.Gui, PeSubsystem.Read(TestEnv.BuildPe(0x20b, 2)));
    }

    [Fact]
    public void Read_Console_Pe32Plus_ReturnsConsole()
    {
        Assert.Equal(PeSubsystemKind.Console, PeSubsystem.Read(TestEnv.BuildPe(0x20b, 3)));
    }

    [Fact]
    public void Read_UnknownSubsystemValue_ReturnsUnknown()
    {
        Assert.Equal(PeSubsystemKind.Unknown, PeSubsystem.Read(TestEnv.BuildPe(0x10b, 9)));
    }

    [Fact]
    public void Read_BadOptionalMagic_ReturnsUnknown()
    {
        Assert.Equal(PeSubsystemKind.Unknown, PeSubsystem.Read(TestEnv.BuildPe(0x107, 2)));
    }

    [Fact]
    public void Read_MissingMzMagic_ReturnsUnknown()
    {
        var b = TestEnv.BuildPe(0x10b, 2);
        b[0] = 0x00;
        b[1] = 0x00;
        Assert.Equal(PeSubsystemKind.Unknown, PeSubsystem.Read(b));
    }

    [Fact]
    public void Read_BadPeSignature_ReturnsUnknown()
    {
        var b = TestEnv.BuildPe(0x10b, 2);
        b[0x80] = 0x00;
        Assert.Equal(PeSubsystemKind.Unknown, PeSubsystem.Read(b));
    }

    [Fact]
    public void Read_TooShortForDosHeader_ReturnsUnknown()
    {
        Assert.Equal(PeSubsystemKind.Unknown, PeSubsystem.Read(new byte[16]));
    }

    [Fact]
    public void Read_TooShortForSubsystem_ReturnsUnknown()
    {
        var full = TestEnv.BuildPe(0x10b, 2);
        var cut = new byte[full.Length - 4];
        Array.Copy(full, cut, cut.Length);
        Assert.Equal(PeSubsystemKind.Unknown, PeSubsystem.Read(cut));
    }

    [Fact]
    public void Read_NullBuffer_ReturnsUnknown()
    {
        Assert.Equal(PeSubsystemKind.Unknown, PeSubsystem.Read((byte[])null!));
    }

    [Fact]
    public void Read_ELfanewOverflow_ReturnsUnknown()
    {
        var b = TestEnv.BuildPe(0x10b, 2);
        b[0x3C] = 0xff;
        b[0x3D] = 0xff;
        b[0x3E] = 0xff;
        b[0x3F] = 0xff;
        Assert.Equal(PeSubsystemKind.Unknown, PeSubsystem.Read(b));
    }

    [Fact]
    public void Read_ELfanewIntMaxValue_ReturnsUnknown_DoesNotThrow()
    {
        var b = TestEnv.BuildPe(0x10b, 2);
        WriteLfanew(b, 0x7FFFFFFFu);
        Assert.Equal(PeSubsystemKind.Unknown, PeSubsystem.Read(b));
    }

    [Theory]
    [InlineData(0x7FFFFFFFu)]
    [InlineData(0x7FFFFFE0u)]
    [InlineData(0x7FFFFFA3u)]
    public void Read_CraftedOversizedELfanew_ReturnsUnknown_DoesNotThrow(uint lfanew)
    {
        var b = TestEnv.BuildPe(0x10b, 2);
        WriteLfanew(b, lfanew);

        Assert.Equal(PeSubsystemKind.Unknown, PeSubsystem.Read(b));
    }

    [Fact]
    public void Read_CraftedOversizedELfanew_ViaFile_ReturnsUnknown()
    {
        var b = TestEnv.BuildPe(0x10b, 2);
        WriteLfanew(b, 0x7FFFFFFFu);
        var path = Path.Combine(Path.GetTempPath(), $"ssd-pe-ovf-{Guid.NewGuid():N}.exe");
        try
        {
            File.WriteAllBytes(path, b);
            Assert.Equal(PeSubsystemKind.Unknown, PeSubsystem.Read(path));
        }
        finally
        {
            try { File.Delete(path); } catch { }
        }
    }

    private static void WriteLfanew(byte[] b, uint value)
    {
        b[0x3C] = (byte)(value & 0xff);
        b[0x3D] = (byte)((value >> 8) & 0xff);
        b[0x3E] = (byte)((value >> 16) & 0xff);
        b[0x3F] = (byte)((value >> 24) & 0xff);
    }

    [Fact]
    public void Read_NonExistentFile_ReturnsUnknown()
    {
        Assert.Equal(
            PeSubsystemKind.Unknown,
            PeSubsystem.Read(Path.Combine(Path.GetTempPath(), $"no-such-{Guid.NewGuid():N}.exe")));
    }

    [Fact]
    public void Read_DirectoryPath_ReturnsUnknown()
    {
        Assert.Equal(PeSubsystemKind.Unknown, PeSubsystem.Read(Path.GetTempPath()));
    }

    [Fact]
    public void Read_GuiPe_WrittenToTempFile_RoundTrips()
    {
        var path = Path.Combine(Path.GetTempPath(), $"ssd-pe-{Guid.NewGuid():N}.exe");
        try
        {
            File.WriteAllBytes(path, TestEnv.BuildPe(0x10b, 2));
            Assert.Equal(PeSubsystemKind.Gui, PeSubsystem.Read(path));
        }
        finally
        {
            try { File.Delete(path); } catch { }
        }
    }

    [Fact]
    public void HasCertificateTable_UnsignedPe_ReturnsFalse()
    {
        Assert.False(PeSubsystem.HasCertificateTable(TestEnv.BuildPe(0x10b, 2)));
        Assert.False(PeSubsystem.HasCertificateTable(TestEnv.BuildPe(0x20b, 2)));
    }

    [Fact]
    public void HasCertificateTable_NonPe_ReturnsFalse()
    {
        Assert.False(PeSubsystem.HasCertificateTable(Encoding.UTF8.GetBytes("not-a-pe")));
        Assert.False(PeSubsystem.HasCertificateTable((byte[])null!));
        Assert.False(PeSubsystem.HasCertificateTable(new byte[16]));
    }

    [Fact]
    public void HasCertificateTable_CertDirectoryPresent_ReturnsTrue()
    {
        var pe32 = TestEnv.BuildPe(0x10b, 2, certTableSize: 0x200);
        var pe32Plus = TestEnv.BuildPe(0x20b, 2, certTableSize: 0x200);
        Assert.True(PeSubsystem.HasCertificateTable(pe32));
        Assert.True(PeSubsystem.HasCertificateTable(pe32Plus));
    }

    [Fact]
    public void HasCertificateTable_ZeroSizeDirectory_ReturnsFalse()
    {
        Assert.False(PeSubsystem.HasCertificateTable(
            TestEnv.BuildPe(0x10b, 2, certTableSize: 0, includeCertDirectory: true)));
    }

    [Fact]
    public void HasCertificateTable_Path_UnsignedPe_ReturnsFalse()
    {
        var path = Path.Combine(Path.GetTempPath(), $"ssd-pe-unsigned-{Guid.NewGuid():N}.exe");
        try
        {
            File.WriteAllBytes(path, TestEnv.BuildPe(0x10b, 2));
            Assert.False(PeSubsystem.HasCertificateTable(path));
        }
        finally
        {
            try { File.Delete(path); } catch { }
        }
    }

    [Fact]
    public void Read_BundledExe_BestEffort_IsGuiOrUnknown()
    {
        var path = SsgPath.ResolveSsgBinary();
        if (path is null || !File.Exists(path)) return;

        string bundledDir = Path.Combine(AppContext.BaseDirectory, "binaries");
        if (!IsUnder(path, bundledDir)) return;

        var kind = PeSubsystem.Read(path);
        Assert.True(
            kind == PeSubsystemKind.Gui || kind == PeSubsystemKind.Unknown,
            $"bundled ssg at {path} classified as {kind}; a bundled exe must be Gui or Unknown, never Console");
    }

    private static bool IsUnder(string path, string dir)
    {
        try
        {
            string full = Path.GetFullPath(path);
            string root = Path.GetFullPath(dir)
                .TrimEnd(Path.DirectorySeparatorChar, Path.AltDirectorySeparatorChar)
                + Path.DirectorySeparatorChar;
            return full.StartsWith(root, StringComparison.OrdinalIgnoreCase);
        }
        catch
        {
            return false;
        }
    }
}
