using System;
using System.IO;
using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class LoggingTempRootGuardTests
{
    [Fact]
    public void UnscopedLog_WritesUnderTheTestTempRoot_NotTheUserHome()
    {
        lock (TestEnv.EnvGate)
        {
            string marker = "f137-guard-" + Guid.NewGuid().ToString("N");
            Logging.Log("guard probe " + marker);

            string logPath = Logging.LogFilePathForToday();
            string tempRoot = Path.GetTempPath();
            string userSigmashake = Path.Combine(
                Environment.GetFolderPath(Environment.SpecialFolder.UserProfile), ".sigmashake");

            Assert.True(
                IsUnder(logPath, tempRoot),
                $"unscoped log path must be under the temp root {tempRoot}, was {logPath}");
            Assert.False(
                IsUnder(logPath, userSigmashake),
                $"unscoped log path must not be under {userSigmashake}, was {logPath}");
            Assert.True(File.Exists(logPath), "the unscoped Logging.Log call must create its daily file");
            Assert.Contains(marker, TestEnv.ReadAllTextShared(logPath));
        }
    }

    [Fact]
    public void ProcessHome_ResolvesUnderTheTempRoot_WhenNoScopeIsActive()
    {
        lock (TestEnv.EnvGate)
        {
            string home = Paths.SigmashakeHome();
            string tempRoot = Path.GetTempPath();

            Assert.True(
                IsUnder(home, tempRoot),
                $"Paths.SigmashakeHome() must be under the temp root {tempRoot}, was {home}");
        }
    }

    private static bool IsUnder(string path, string root)
    {
        string normalizedRoot = Path.TrimEndingDirectorySeparator(Path.GetFullPath(root));
        string normalizedPath = Path.GetFullPath(path);
        return normalizedPath.StartsWith(
            normalizedRoot + Path.DirectorySeparatorChar,
            StringComparison.OrdinalIgnoreCase);
    }
}
