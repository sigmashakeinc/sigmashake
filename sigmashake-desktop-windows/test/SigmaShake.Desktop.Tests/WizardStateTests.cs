using System.IO;
using System.Text.Json;
using SigmaShake.Desktop.Integration;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class WizardStateTests
{
    [Fact]
    public void Load_NoFile_ReturnsEmptyIncompleteState()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("wizard-empty");

            var state = WizardState.Load();

            Assert.Null(state.Profile);
            Assert.Null(state.Agent);
            Assert.Null(state.AuthCompleted);
            Assert.False(state.SetupCompleted);
            Assert.False(WizardState.IsComplete());
        }
    }

    [Fact]
    public void Save_ThenLoad_RoundTripsAllFields()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("wizard-roundtrip");

            var saved = WizardState.Save(s =>
            {
                s.Profile = "developer";
                s.Agent = "claude-code";
                s.AuthCompleted = true;
                s.SetupCompleted = true;
            });

            Assert.Equal("developer", saved.Profile);
            Assert.Equal("claude-code", saved.Agent);
            Assert.True(saved.AuthCompleted);
            Assert.True(saved.SetupCompleted);

            var reloaded = WizardState.Load();
            Assert.Equal("developer", reloaded.Profile);
            Assert.Equal("claude-code", reloaded.Agent);
            Assert.True(reloaded.AuthCompleted);
            Assert.True(reloaded.SetupCompleted);
            Assert.True(WizardState.IsComplete());
        }
    }

    [Fact]
    public void Save_IsAPatchMerge_PreservingUntouchedFields()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("wizard-merge");

            WizardState.Save(s =>
            {
                s.Profile = "developer";
                s.Agent = "cursor";
            });

            WizardState.Save(s => s.SetupCompleted = true);

            var merged = WizardState.Load();
            Assert.Equal("developer", merged.Profile);
            Assert.Equal("cursor", merged.Agent);
            Assert.True(merged.SetupCompleted);
        }
    }

    [Fact]
    public void Save_WritesCamelCaseJson()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("wizard-camel");

            WizardState.Save(s =>
            {
                s.Profile = "operator";
                s.AuthCompleted = true;
                s.SetupCompleted = true;
            });

            var json = File.ReadAllText(home.Path("wizard.json"));
            using var doc = JsonDocument.Parse(json);
            var root = doc.RootElement;

            Assert.Equal("operator", root.GetProperty("profile").GetString());
            Assert.True(root.GetProperty("authCompleted").GetBoolean());
            Assert.True(root.GetProperty("setupCompleted").GetBoolean());
            Assert.False(root.TryGetProperty("Profile", out _));
        }
    }

    [Fact]
    public void IsComplete_TracksSetupCompletedFlag()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("wizard-iscomplete");

            Assert.False(WizardState.IsComplete());

            WizardState.Save(s => s.SetupCompleted = true);
            Assert.True(WizardState.IsComplete());
        }
    }

    [Fact]
    public void Load_MalformedJson_DegradesToEmptyState()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("wizard-malformed");
            File.WriteAllText(home.Path("wizard.json"), "{ this is not valid json ");

            var state = WizardState.Load();

            Assert.Null(state.Profile);
            Assert.False(state.SetupCompleted);
        }
    }
}
