using System.IO;
using System.Text.Json;
using SigmaShake.Desktop.Integration;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class StateExtraTests
{

    [Fact]
    public void UpdateState_AlreadyNotified_NullHash_IsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("xs-update-nullhash");

            UpdateState.MarkNotified("hash-abc", "0.1.57");

            Assert.False(UpdateState.AlreadyNotified(null!));
        }
    }

    [Fact]
    public void UpdateState_MarkNotified_EmptyHash_StillNotDedupedByEmptyQuery()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("xs-update-storeempty");

            UpdateState.MarkNotified("", "0.0.0");

            Assert.False(UpdateState.AlreadyNotified(""));
            var path = home.Path("desktop-update-state.json");
            Assert.True(File.Exists(path));
            using var doc = JsonDocument.Parse(File.ReadAllText(path));
            Assert.Equal("0.0.0", doc.RootElement.GetProperty("notifiedVersion").GetString());
        }
    }

    [Fact]
    public void UpdateState_MarkNotified_OverExistingFile_ReplacesInPlace()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("xs-update-replace");

            UpdateState.MarkNotified("hash-1", "0.1.0");
            var path = home.Path("desktop-update-state.json");
            Assert.True(File.Exists(path));

            UpdateState.MarkNotified("hash-2", "0.2.0");

            using var doc = JsonDocument.Parse(File.ReadAllText(path));
            var root = doc.RootElement;
            Assert.Equal("hash-2", root.GetProperty("notifiedHash").GetString());
            Assert.Equal("0.2.0", root.GetProperty("notifiedVersion").GetString());

            Assert.True(UpdateState.AlreadyNotified("hash-2"));
            Assert.False(UpdateState.AlreadyNotified("hash-1"));
        }
    }

    [Fact]
    public void UpdateState_Load_MalformedJson_RecoversAndDoesNotDedup()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("xs-update-malformed");
            File.WriteAllText(home.Path("desktop-update-state.json"), "{ not valid json ");

            Assert.False(UpdateState.AlreadyNotified("anything"));
        }
    }

    [Fact]
    public void UpdateState_Load_JsonNullLiteral_RecoversToEmpty()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("xs-update-nullliteral");
            File.WriteAllText(home.Path("desktop-update-state.json"), "null");

            Assert.False(UpdateState.AlreadyNotified("hash-anything"));
        }
    }

    [Fact]
    public void UpdateState_MarkNotified_AfterMalformedFile_HealsState()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("xs-update-heal");
            var path = home.Path("desktop-update-state.json");
            File.WriteAllText(path, "}}garbage{{");

            UpdateState.MarkNotified("hash-healed", "1.0.0");

            using var doc = JsonDocument.Parse(File.ReadAllText(path));
            Assert.Equal("hash-healed", doc.RootElement.GetProperty("notifiedHash").GetString());
            Assert.True(UpdateState.AlreadyNotified("hash-healed"));
        }
    }

    [Fact]
    public void WizardState_Load_JsonNullLiteral_ReturnsEmptyState()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("xs-wiz-nullliteral");
            File.WriteAllText(home.Path("wizard.json"), "null");

            var state = WizardState.Load();

            Assert.Null(state.Profile);
            Assert.Null(state.Agent);
            Assert.Null(state.AuthCompleted);
            Assert.False(state.SetupCompleted);
            Assert.False(WizardState.IsComplete());
        }
    }

    [Fact]
    public void WizardState_Load_ReadsHandWrittenCamelCaseFile()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("xs-wiz-readcamel");
            File.WriteAllText(
                home.Path("wizard.json"),
                "{\"profile\":\"operator\",\"agent\":\"codex\",\"authCompleted\":true,\"setupCompleted\":true}");

            var state = WizardState.Load();

            Assert.Equal("operator", state.Profile);
            Assert.Equal("codex", state.Agent);
            Assert.True(state.AuthCompleted);
            Assert.True(state.SetupCompleted);
            Assert.True(WizardState.IsComplete());
        }
    }

    [Fact]
    public void WizardState_Save_NoOpPatch_PersistsEmptyDefaults()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("xs-wiz-noop");

            var saved = WizardState.Save(_ => { });

            Assert.Null(saved.Profile);
            Assert.Null(saved.Agent);
            Assert.Null(saved.AuthCompleted);
            Assert.False(saved.SetupCompleted);

            var path = home.Path("wizard.json");
            Assert.True(File.Exists(path));
            using var doc = JsonDocument.Parse(File.ReadAllText(path));
            var root = doc.RootElement;
            Assert.Equal(JsonValueKind.Null, root.GetProperty("profile").ValueKind);
            Assert.Equal(JsonValueKind.Null, root.GetProperty("authCompleted").ValueKind);
            Assert.False(root.GetProperty("setupCompleted").GetBoolean());
        }
    }

    [Fact]
    public void WizardState_Save_SecondSave_OverwritesExistingFile_AndPreservesNullableAuth()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("xs-wiz-replace");

            WizardState.Save(s =>
            {
                s.Profile = "developer";
                s.AuthCompleted = true;
            });

            var merged = WizardState.Save(s => s.SetupCompleted = true);

            Assert.Equal("developer", merged.Profile);
            Assert.True(merged.AuthCompleted);
            Assert.True(merged.SetupCompleted);

            var reloaded = WizardState.Load();
            Assert.Equal("developer", reloaded.Profile);
            Assert.True(reloaded.AuthCompleted);
            Assert.True(reloaded.SetupCompleted);
        }
    }

    [Fact]
    public void WizardState_Save_CanFlipAuthCompletedBackToFalseAndNull()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("xs-wiz-authflip");

            WizardState.Save(s => s.AuthCompleted = true);

            var falsed = WizardState.Save(s => s.AuthCompleted = false);
            Assert.False(falsed.AuthCompleted);
            Assert.Equal(false, WizardState.Load().AuthCompleted);

            var nulled = WizardState.Save(s => s.AuthCompleted = null);
            Assert.Null(nulled.AuthCompleted);
            Assert.Null(WizardState.Load().AuthCompleted);
        }
    }

    [Fact]
    public void WizardState_IsComplete_FalseWhenFileExplicitlySetsSetupCompletedFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("xs-wiz-explicitfalse");
            File.WriteAllText(
                home.Path("wizard.json"),
                "{\"profile\":\"developer\",\"setupCompleted\":false}");

            Assert.False(WizardState.IsComplete());

            WizardState.Save(s => s.SetupCompleted = true);
            Assert.True(WizardState.IsComplete());
        }
    }

    [Fact]
    public void WizardState_Save_MalformedFile_DegradesThenWritesCleanState()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("xs-wiz-malformedsave");
            var path = home.Path("wizard.json");
            File.WriteAllText(path, "{ broken json ::: ");

            var saved = WizardState.Save(s =>
            {
                s.Profile = "operator";
                s.SetupCompleted = true;
            });

            Assert.Equal("operator", saved.Profile);
            Assert.True(saved.SetupCompleted);

            using var doc = JsonDocument.Parse(File.ReadAllText(path));
            Assert.Equal("operator", doc.RootElement.GetProperty("profile").GetString());
            Assert.True(WizardState.IsComplete());
        }
    }
}
