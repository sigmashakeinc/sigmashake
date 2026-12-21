using SigmaShake.Desktop.Integration;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class SingleInstanceTests
{
    [Theory]
    [InlineData(@"C:\Program Files\SigmaShakeDesktop\SigmaShakeDesktop.exe")]
    [InlineData(@"C:\Users\u\AppData\Local\com.sigmashake.desktop\SigmaShakeDesktop.exe --status")]
    [InlineData("com.sigmashake.desktop")]
    public void IsSigmaShakeDesktopCmdline_True_ForDesktopCommandLines(string cmdline)
    {
        Assert.True(SingleInstance.IsSigmaShakeDesktopCmdline(cmdline));
    }

    [Fact]
    public void IsSigmaShakeDesktopCmdline_IsCaseInsensitive()
    {
        Assert.True(SingleInstance.IsSigmaShakeDesktopCmdline(
            @"C:\X\SIGMASHAKEDESKTOP.EXE"));
        Assert.True(SingleInstance.IsSigmaShakeDesktopCmdline(
            "COM.SIGMASHAKE.DESKTOP"));
    }

    [Theory]
    [InlineData(@"C:\Windows\System32\svchost.exe -k netsvcs")]
    [InlineData(@"C:\Users\u\AppData\Local\Programs\claude\claude.exe")]
    [InlineData("ssg serve --port 5599 --host 127.0.0.1")]
    [InlineData("sigmashake-electrobun")]
    [InlineData("")]
    public void IsSigmaShakeDesktopCmdline_False_ForUnrelatedCommandLines(string cmdline)
    {
        Assert.False(SingleInstance.IsSigmaShakeDesktopCmdline(cmdline));
    }
}
