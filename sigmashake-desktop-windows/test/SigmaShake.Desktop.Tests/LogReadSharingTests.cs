using System;
using System.Collections.Generic;
using System.IO;
using System.Text.RegularExpressions;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class LogReadSharingTests
{
    private static readonly Regex PlainRead = new(
        @"File\.(ReadAllText|ReadAllLines|ReadLines|ReadAllBytes|OpenRead|OpenText)\(([^;]*)",
        RegexOptions.CultureInvariant);

    private static readonly Regex LogPathVar = new(
        @"\b(?:var|string)\s+(\w+)\s*=\s*(?:SigmaShake\.Desktop\.Core\.)?Logging\.LogFilePathForToday\(\)",
        RegexOptions.CultureInvariant);

    private static string TestSourceDir()
    {
        var dir = AppContext.BaseDirectory;
        for (var i = 0; i < 12 && dir is not null; i++)
        {
            if (File.Exists(Path.Combine(dir, "SigmaShakeDesktop.sln")))
            {
                return Path.Combine(dir, "test", "SigmaShake.Desktop.Tests");
            }

            dir = Path.GetDirectoryName(dir);
        }

        throw new InvalidOperationException("project root (SigmaShakeDesktop.sln) not found");
    }

    internal static List<string> FindPlainLogReads(string source)
    {
        var vars = new List<string>();
        foreach (Match m in LogPathVar.Matches(source))
        {
            vars.Add(m.Groups[1].Value);
        }

        var hits = new List<string>();
        var lines = source.Split('\n');
        for (var i = 0; i < lines.Length; i++)
        {
            var m = PlainRead.Match(lines[i]);
            if (!m.Success || lines[i].Contains("Assert.Throws<IOException>", StringComparison.Ordinal))
            {
                continue;
            }

            var arg = m.Groups[2].Value;
            var readsLog = arg.Contains("LogFilePathForToday", StringComparison.Ordinal);
            foreach (var v in vars)
            {
                if (Regex.IsMatch(arg, @"\b" + Regex.Escape(v) + @"\b"))
                {
                    readsLog = true;
                }
            }

            if (readsLog)
            {
                hits.Add($"line {i + 1}: {lines[i].Trim()}");
            }
        }

        return hits;
    }

    [Fact]
    public void Finder_FlagsAPlainReadOfTheLog_AndNotASharedRead()
    {
        Assert.Single(FindPlainLogReads("var t = File.ReadAllText(Logging.LogFilePathForToday());"));
        Assert.Single(FindPlainLogReads("var p = Logging.LogFilePathForToday();\nvar t = File.ReadAllLines(p);"));
        Assert.Empty(FindPlainLogReads("var t = TestEnv.ReadAllTextShared(Logging.LogFilePathForToday());"));
        Assert.Empty(FindPlainLogReads("var p = Logging.LogFilePathForToday();\nvar t = TestEnv.ReadAllLinesShared(p);"));
        Assert.Empty(FindPlainLogReads("var t = File.ReadAllText(home.Path(\"wizard.json\"));"));
        Assert.Empty(FindPlainLogReads("var p = Logging.LogFilePathForToday();\nAssert.Throws<IOException>(() => File.ReadAllText(p));"));
    }

    [Fact]
    public void NoTestReadsTheDesktopLogWithAPlainFileRead()
    {
        var offenders = new List<string>();
        foreach (var file in Directory.EnumerateFiles(TestSourceDir(), "*.cs", SearchOption.AllDirectories))
        {
            if (string.Equals(Path.GetFileName(file), "LogReadSharingTests.cs", StringComparison.Ordinal))
            {
                continue;
            }

            foreach (var hit in FindPlainLogReads(File.ReadAllText(file)))
            {
                offenders.Add(Path.GetFileName(file) + " " + hit);
            }
        }

        Assert.True(offenders.Count == 0,
            "plain File read of the shared desktop log (use TestEnv.ReadAllTextShared): " + string.Join("; ", offenders));
    }
}
