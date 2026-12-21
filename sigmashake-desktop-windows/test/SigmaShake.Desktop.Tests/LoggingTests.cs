using System;
using System.Globalization;
using System.IO;
using System.Text.RegularExpressions;
using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class LoggingTests
{
    private static readonly Regex RecordLine =
        new(@"^\[\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z\] ", RegexOptions.Compiled);

    [Fact]
    public void ReadAllTextShared_ReadsALogFileThatAnotherWriterHoldsOpen()
    {
        string dir = TestEnv.NewTempDir("logging-shared");
        try
        {
            string path = System.IO.Path.Combine(dir, "held.log");
            using var writer = new FileStream(path, FileMode.Create, FileAccess.Write, FileShare.Read);
            byte[] bytes = System.Text.Encoding.UTF8.GetBytes("held line\n");
            writer.Write(bytes, 0, bytes.Length);
            writer.Flush();

            if (OperatingSystem.IsWindows())
            {
                Assert.Throws<IOException>(() => File.ReadAllText(path));
            }
        }
        finally
        {
            TestEnv.TryDeleteDir(dir);
        }
    }

    [Fact]
    public void ReadAllTextShared_ReadsThroughAnOpenWriter_WhichAllowsReadWriteSharing()
    {
        string dir = TestEnv.NewTempDir("logging-shared2");
        try
        {
            string path = System.IO.Path.Combine(dir, "held.log");
            using var writer = new FileStream(path, FileMode.Create, FileAccess.Write, FileShare.ReadWrite);
            byte[] bytes = System.Text.Encoding.UTF8.GetBytes("one\ntwo\n");
            writer.Write(bytes, 0, bytes.Length);
            writer.Flush();

            Assert.Equal("one\ntwo\n", TestEnv.ReadAllTextShared(path));
            Assert.Equal(new[] { "one", "two" }, TestEnv.ReadAllLinesShared(path));
        }
        finally
        {
            TestEnv.TryDeleteDir(dir);
        }
    }

    [Fact]
    public void LogFilePathForToday_IsUtcDatedFileUnderHome()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("logging-path");

            string path = Logging.LogFilePathForToday();
            string expectedDay = DateTime.UtcNow.ToString("yyyy-MM-dd", CultureInfo.InvariantCulture);

            Assert.Equal(home.Path($"desktop.{expectedDay}.log"), path);
        }
    }

    [Fact]
    public void LogFilePathForToday_FileNameMatchesUtcConvention()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("logging-name");

            string path = Logging.LogFilePathForToday();
            string name = System.IO.Path.GetFileName(path);

            Assert.StartsWith("desktop.", name);
            Assert.EndsWith(".log", name);
            Assert.Matches(@"^desktop\.\d{4}-\d{2}-\d{2}\.log$", name);
        }
    }

    [Fact]
    public void LogFilePathForToday_IsStableAcrossCallsWithinSameDay()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("logging-stable");

            string a = Logging.LogFilePathForToday();
            string b = Logging.LogFilePathForToday();

            Assert.Equal(a, b);
        }
    }

    [Fact]
    public void Log_CreatesFileWhenMissing()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("logging-create");
            string path = Logging.LogFilePathForToday();

            Logging.Log("first boot");

            Assert.True(File.Exists(path));
        }
    }

    [Fact]
    public void Log_WritesTheGivenLine()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("logging-content");

            Logging.Log("hello world");

            string text = TestEnv.ReadAllTextShared(Logging.LogFilePathForToday());
            Assert.Contains("hello world", text);
        }
    }

    [Fact]
    public void Log_PrependsIso8601UtcTimestamp()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("logging-stamp");

            string marker = Guid.NewGuid().ToString("N");
            Logging.Log($"stamped {marker}");

            string[] lines = TestEnv.ReadAllLinesShared(Logging.LogFilePathForToday())
                .Where(l => l.Contains(marker, StringComparison.Ordinal)).ToArray();
            Assert.Single(lines);
            Assert.Matches(RecordLine, lines[0]);
            Assert.EndsWith($" stamped {marker}", lines[0]);
        }
    }

    [Fact]
    public void Log_RecordEndsWithNewline()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("logging-newline");

            Logging.Log("line-a");

            string text = TestEnv.ReadAllTextShared(Logging.LogFilePathForToday());
            Assert.EndsWith("\n", text);
        }
    }

    [Fact]
    public void Log_MultipleCalls_AppendInOrder()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("logging-append");

            string marker = Guid.NewGuid().ToString("N");
            Logging.Log($"one {marker}");
            Logging.Log($"two {marker}");
            Logging.Log($"three {marker}");

            string[] lines = TestEnv.ReadAllLinesShared(Logging.LogFilePathForToday())
                .Where(l => l.Contains(marker, StringComparison.Ordinal)).ToArray();
            Assert.Equal(3, lines.Length);
            Assert.EndsWith($" one {marker}", lines[0]);
            Assert.EndsWith($" two {marker}", lines[1]);
            Assert.EndsWith($" three {marker}", lines[2]);
            Assert.All(lines, l => Assert.Matches(RecordLine, l));
        }
    }

    [Fact]
    public void Log_DoesNotOverwriteExistingContent()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("logging-preserve");
            string path = Logging.LogFilePathForToday();
            TestEnv.WriteAllTextShared(path, "[preexisting] seed\n");

            Logging.Log("appended");

            string text = TestEnv.ReadAllTextShared(path);
            Assert.Contains("[preexisting] seed", text);
            Assert.Contains("appended", text);
        }
    }

    [Fact]
    public void Log_CreatesHomeDirectoryWhenAbsent()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("logging-mkdir");
            string nested = System.IO.Path.Combine(home.HomeDir, "nested", "deeper");
            Environment.SetEnvironmentVariable("SIGMASHAKE_HOME", nested);

            Logging.Log("auto-created dir");

            string path = Logging.LogFilePathForToday();
            Assert.True(Directory.Exists(nested));
            Assert.True(File.Exists(path));
            Assert.Contains("auto-created dir", TestEnv.ReadAllTextShared(path));
        }
    }

    [Fact]
    public void Log_EmptyString_StillWritesTimestampedRecord()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("logging-empty");

            Logging.Log("");

            string[] lines = TestEnv.ReadAllLinesShared(Logging.LogFilePathForToday());
            Assert.Contains(lines, l => RecordLine.IsMatch(l) && l.EndsWith("Z] ", StringComparison.Ordinal));
        }
    }

    [Fact]
    public void Log_WhitespaceLine_IsPreserved()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("logging-ws");

            Logging.Log("   ");

            string[] lines = TestEnv.ReadAllLinesShared(Logging.LogFilePathForToday());
            Assert.Contains(lines, l => RecordLine.IsMatch(l) && l.EndsWith("Z]    ", StringComparison.Ordinal));
        }
    }

    [Fact]
    public void Log_LineWithEmbeddedNewlines_IsWrittenVerbatim()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("logging-multiline");

            Logging.Log("part1\npart2");

            string text = TestEnv.ReadAllTextShared(Logging.LogFilePathForToday());
            Assert.Contains("part1\npart2", text);
            Assert.Matches(RecordLine, text);
            Assert.EndsWith("\n", text);
        }
    }

    [Fact]
    public void Log_NeverThrows_OnNullLine()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("logging-null");

            var ex = Record.Exception(() => Logging.Log(null!));
            Assert.Null(ex);
        }
    }

    [Fact]
    public void Log_SwallowsErrors_WhenPathIsUnwritable()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("logging-unwritable");
            string blocker = System.IO.Path.Combine(home.HomeDir, "blocker");
            File.WriteAllText(blocker, "i am a file, not a dir");
            Environment.SetEnvironmentVariable("SIGMASHAKE_HOME", blocker);

            var ex = Record.Exception(() => Logging.Log("should be swallowed"));

            Assert.Null(ex);
            Assert.True(File.Exists(blocker));
            Assert.False(Directory.Exists(blocker));
        }
    }
}
