using System;
using System.IO;
using System.Text.Json;
using SigmaShake.Desktop;
using SigmaShake.Desktop.Update;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class ProgramTests
{

    [Fact]
    public void TryHandleHeadless_NoArgs_ReturnsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program");
            using var _ = SuppressConsole();

            var handled = Program.TryHandleHeadless(Array.Empty<string>(), out var exitCode);

            Assert.False(handled);
            Assert.Equal(0, exitCode);
        }
    }

    [Fact]
    public void TryHandleHeadless_Version_HandledExitZero()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program");
            using var _ = SuppressConsole();

            var handled = Program.TryHandleHeadless(new[] { "--version" }, out var exitCode);

            Assert.True(handled);
            Assert.Equal(0, exitCode);
        }
    }

    [Fact]
    public void TryHandleHeadless_Status_HandledExitZero()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program");
            using var _ = SuppressConsole();

            var handled = Program.TryHandleHeadless(new[] { "--status" }, out var exitCode);

            Assert.True(handled);
            Assert.Equal(0, exitCode);
        }
    }

    [Fact]
    public void TryHandleHeadless_CliVersion_Handled()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program");
            using var _ = SuppressConsole();

            var handled = Program.TryHandleHeadless(new[] { "--cli", "version" }, out var exitCode);

            Assert.True(handled);
            Assert.Equal(0, exitCode);
        }
    }

    [Fact]
    public void TryHandleHeadless_CliStatus_Handled()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program");
            using var _ = SuppressConsole();

            var handled = Program.TryHandleHeadless(new[] { "--cli", "status" }, out var exitCode);

            Assert.True(handled);
            Assert.Equal(0, exitCode);
        }
    }

    [Fact]
    public void TryHandleHeadless_CliBogusSub_DefaultsToStatus_Handled()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program");
            using var sw = SuppressConsole();

            var handled = Program.TryHandleHeadless(new[] { "--cli", "bogus" }, out var exitCode);

            Assert.True(handled);
            Assert.Equal(0, exitCode);
            using var doc = JsonDocument.Parse(sw.Writer.ToString());
            Assert.Equal("status", doc.RootElement.GetProperty("command").GetString());
        }
    }

    [Fact]
    public void TryHandleHeadless_CliNoSub_DefaultsToStatus_Handled()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program");
            using var sw = SuppressConsole();

            var handled = Program.TryHandleHeadless(new[] { "--cli" }, out var exitCode);

            Assert.True(handled);
            Assert.Equal(0, exitCode);
            using var doc = JsonDocument.Parse(sw.Writer.ToString());
            Assert.Equal("status", doc.RootElement.GetProperty("command").GetString());
        }
    }

    [Fact]
    public void TryHandleHeadless_RulesFilePath_ReturnsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program");
            using var _ = SuppressConsole();

            var handled = Program.TryHandleHeadless(new[] { "somefile.rules" }, out var exitCode);

            Assert.False(handled);
            Assert.Equal(0, exitCode);
        }
    }

    [Fact]
    public void TryHandleHeadless_DeepLink_ReturnsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program");
            using var _ = SuppressConsole();

            var handled = Program.TryHandleHeadless(new[] { "sigmashake://x" }, out var exitCode);

            Assert.False(handled);
            Assert.Equal(0, exitCode);
        }
    }

    [Fact]
    public void TryHandleHeadless_VersionFlag_IsCaseInsensitive()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program");
            using var _ = SuppressConsole();

            var handled = Program.TryHandleHeadless(new[] { "--VERSION" }, out var exitCode);

            Assert.True(handled);
            Assert.Equal(0, exitCode);
        }
    }

    [Fact]
    public void TryHandleHeadless_FlagAfterPassthroughTokens_IsScanned()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program");
            using var sw = SuppressConsole();

            var handled = Program.TryHandleHeadless(new[] { "launcher-token", "--status" }, out var exitCode);

            Assert.True(handled);
            Assert.Equal(0, exitCode);
            using var doc = JsonDocument.Parse(sw.Writer.ToString());
            Assert.Equal("status", doc.RootElement.GetProperty("command").GetString());
        }
    }

    [Fact]
    public void TryHandleHeadless_RollbackCheck_NoRollbackPoint_HandledExitOne()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program-rollback-check");
            using var sw = SuppressConsole();

            var handled = Program.TryHandleHeadless(new[] { "--rollback-check" }, out var exitCode);

            Assert.True(handled);
            Assert.Equal(1, exitCode);
            Assert.Contains("no previous desktop version is retained", sw.Writer.ToString());
        }
    }

    [Fact]
    public void TryHandleHeadless_Rollback_NoRollbackPoint_BehavesSameAsCheck_ExitOne()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program-rollback");
            using var sw = SuppressConsole();

            var handled = Program.TryHandleHeadless(new[] { "--rollback" }, out var exitCode);

            Assert.True(handled);
            Assert.Equal(1, exitCode);
            Assert.Contains("no previous desktop version is retained", sw.Writer.ToString());
        }
    }

    [Fact]
    public void RunRollback_Check_PlainTextOutput_NotJson()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program-rollback-plaintext");
            using var sw = SuppressConsole();

            var exitCode = Program.RunRollback(perform: false);

            Assert.Equal(1, exitCode);
            Assert.ThrowsAny<JsonException>(() => JsonDocument.Parse(sw.Writer.ToString()));
        }
    }

    [Fact]
    public void PrintVersion_EmitsExpectedJsonPayload()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program");
            using var sw = SuppressConsole();

            Program.PrintVersion();

            using var doc = JsonDocument.Parse(sw.Writer.ToString());
            var root = doc.RootElement;

            Assert.Equal("version", root.GetProperty("command").GetString());
            Assert.True(root.GetProperty("ok").GetBoolean());
            Assert.Equal("sigmashake-desktop-windows", root.GetProperty("name").GetString());
            Assert.Equal(AppInfo.Version, root.GetProperty("version").GetString());
            Assert.Equal("win32", root.GetProperty("platform").GetString());
            Assert.Equal(AppInfo.Arch, root.GetProperty("arch").GetString());
        }
    }

    [Fact]
    public void PrintStatus_NoWizardFile_ReportsWizardNotPresent()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program");
            using var sw = SuppressConsole();

            Program.PrintStatus();

            using var doc = JsonDocument.Parse(sw.Writer.ToString());
            var root = doc.RootElement;

            AssertCommonStatusShape(root, home.HomeDir);

            var wizard = root.GetProperty("wizard");
            Assert.False(wizard.GetProperty("exists").GetBoolean());
            Assert.Equal(home.Path("wizard.json"), wizard.GetProperty("path").GetString());
            Assert.Equal(JsonValueKind.Null, wizard.GetProperty("state").ValueKind);
        }
    }

    [Fact]
    public void PrintStatus_ValidWizardFile_ReportsWizardPresentWithState()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program");
            File.WriteAllText(
                home.Path("wizard.json"),
                "{\"profile\":\"operator\",\"agent\":\"codex\",\"authCompleted\":true,\"setupCompleted\":true}");

            using var sw = SuppressConsole();

            Program.PrintStatus();

            using var doc = JsonDocument.Parse(sw.Writer.ToString());
            var root = doc.RootElement;

            AssertCommonStatusShape(root, home.HomeDir);

            var wizard = root.GetProperty("wizard");
            Assert.True(wizard.GetProperty("exists").GetBoolean());

            var state = wizard.GetProperty("state");
            Assert.Equal(JsonValueKind.Object, state.ValueKind);
            Assert.Equal("operator", state.GetProperty("profile").GetString());
            Assert.Equal("codex", state.GetProperty("agent").GetString());
            Assert.True(state.GetProperty("authCompleted").GetBoolean());
            Assert.True(state.GetProperty("setupCompleted").GetBoolean());
        }
    }

    [Fact]
    public void PrintStatus_MalformedWizardFile_GracefullyReportsNotPresent()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program");
            File.WriteAllText(home.Path("wizard.json"), "{ not valid json :::");

            using var sw = SuppressConsole();

            Program.PrintStatus();

            using var doc = JsonDocument.Parse(sw.Writer.ToString());
            var root = doc.RootElement;

            AssertCommonStatusShape(root, home.HomeDir);

            var wizard = root.GetProperty("wizard");
            Assert.False(wizard.GetProperty("exists").GetBoolean());
            Assert.Equal(JsonValueKind.Null, wizard.GetProperty("state").ValueKind);
        }
    }

    [Fact]
    public void PrintStatus_UpdateSigning_MatchesTheEmbeddedKeyConstant()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("program");
            using var sw = SuppressConsole();

            Program.PrintStatus();

            using var doc = JsonDocument.Parse(sw.Writer.ToString());
            var signing = doc.RootElement.GetProperty("updateSigning");
            var key = UpdateSigningKey.PublicKeySpkiHex;

            var expectedArmed = SigmaShake.Desktop.Update.UpdateManifestSignature
                .TryParsePublicKey(key, out _, out _);
            Assert.Equal(expectedArmed, signing.GetProperty("armed").GetBoolean());

            var fingerprint = signing.GetProperty("keyFingerprint").GetString();
            if (key.Length == 0)
            {
                Assert.False(signing.GetProperty("armed").GetBoolean());
                Assert.Equal("", fingerprint);
            }
            else
            {
                var hash = System.Security.Cryptography.SHA256.HashData(System.Text.Encoding.ASCII.GetBytes(key));
                Assert.Equal(Convert.ToHexString(hash).Substring(0, 16).ToLowerInvariant(), fingerprint);
                Assert.Equal(16, fingerprint!.Length);
            }
        }
    }

    private static void AssertCommonStatusShape(JsonElement root, string expectedHome)
    {
        Assert.Equal("status", root.GetProperty("command").GetString());
        Assert.True(root.GetProperty("ok").GetBoolean());
        Assert.Equal(AppInfo.Version, root.GetProperty("version").GetString());
        Assert.Equal("win32", root.GetProperty("platform").GetString());
        Assert.Equal(AppInfo.Arch, root.GetProperty("arch").GetString());

        Assert.Equal(expectedHome, root.GetProperty("sigmashakeHome").GetString());

        var ssg = root.GetProperty("ssgBinary");
        Assert.Equal(JsonValueKind.Object, ssg.ValueKind);
        Assert.True(ssg.TryGetProperty("path", out var pathEl));
        Assert.True(ssg.TryGetProperty("exists", out var existsEl));
        var existsKind = existsEl.ValueKind;
        Assert.True(existsKind == JsonValueKind.True || existsKind == JsonValueKind.False);
        Assert.Equal(pathEl.ValueKind != JsonValueKind.Null, existsEl.GetBoolean());

        var engine = root.GetProperty("engine");
        Assert.Equal(Ssfw.SsfwShell.EngineFloor("win"), engine.GetProperty("engineFloor").GetString());
        Assert.False(string.IsNullOrEmpty(engine.GetProperty("engineVersion").GetString()));
        var status = engine.GetProperty("engineStatus").GetString();
        Assert.Contains(status, new[] { "ok", "below", "unknown" });
        Assert.Equal(status == "ok", engine.GetProperty("engineOk").GetBoolean());
    }

    private static ConsoleCapture SuppressConsole() => new();

    private sealed class ConsoleCapture : IDisposable
    {
        private readonly TextWriter _original;
        public StringWriter Writer { get; }

        public ConsoleCapture()
        {
            _original = Console.Out;
            Writer = new StringWriter();
            Console.SetOut(Writer);
        }

        public void Dispose()
        {
            Console.SetOut(_original);
            Writer.Dispose();
        }
    }
}
