using System;
using System.IO;
using Microsoft.Win32;
using SigmaShake.Desktop.Ui;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class WindowOpacityTests
{
    private static Func<string, string?> Env(string opacity, string transparent) =>
        key => key switch
        {
            "SIGMASHAKE_DESKTOP_OPACITY" => string.IsNullOrEmpty(opacity) ? null : opacity,
            "SIGMASHAKE_DESKTOP_TRANSPARENT" => string.IsNullOrEmpty(transparent) ? null : transparent,
            _ => null,
        };

    [Fact]
    public void Default_Is065()
    {
        Assert.Equal(0.65, WindowOpacity.Default);
    }

    [Theory]
    [InlineData("0", 0.0)]
    [InlineData("1", 1.0)]
    [InlineData("0.5", 0.5)]
    [InlineData(" 0.8 ", 0.8)]
    [InlineData("0.65", 0.65)]
    public void TryParse_AcceptsFiniteUnitInterval(string raw, double want)
    {
        Assert.True(WindowOpacity.TryParse(raw, out var got));
        Assert.Equal(want, got);
    }

    [Theory]
    [InlineData(null)]
    [InlineData("")]
    [InlineData("   ")]
    [InlineData("nope")]
    [InlineData("1.5")]
    [InlineData("-0.1")]
    [InlineData("NaN")]
    [InlineData("Inf")]
    [InlineData("-Inf")]
    public void TryParse_RejectsInvalid(string? raw)
    {
        Assert.False(WindowOpacity.TryParse(raw, out _));
    }

    [Theory]
    [InlineData("1", true)]
    [InlineData("true", true)]
    [InlineData("TRUE", true)]
    [InlineData(" True ", true)]
    [InlineData(null, false)]
    [InlineData("", false)]
    [InlineData("0", false)]
    [InlineData("yes", false)]
    [InlineData("false", false)]
    public void TransparencyEnabled_MatchesLinux(string? raw, bool want)
    {
        Assert.Equal(want, WindowOpacity.TransparencyEnabled(_ => raw));
    }

    [Theory]
    [InlineData("env_wins_over_pref_and_transparent", "0.5", "1", "0.8", 0.5, true)]
    [InlineData("env_opaque", "1", "", null, 1.0, false)]
    [InlineData("env_zero", "0", "", null, 0.0, true)]
    [InlineData("env_whitespace_trimmed", " 0.8 ", "", null, 0.8, true)]
    [InlineData("invalid_env_falls_to_pref", "nope", "", "0.35", 0.35, true)]
    [InlineData("out_of_range_env_falls_to_pref", "1.5", "", "0.5", 0.5, true)]
    [InlineData("empty_env_uses_pref", "", "", "0.65", 0.65, true)]
    [InlineData("invalid_pref_falls_to_transparent_default", "", "true", "abc", 0.65, true)]
    [InlineData("transparent_default_is_065_not_0", "", "1", null, 0.65, true)]
    [InlineData("default_opaque", "", "", null, 1.0, false)]
    [InlineData("nan_env_falls_through", "NaN", "1", null, 0.65, true)]
    [InlineData("pref_opaque", "", "", "1", 1.0, false)]
    public void Resolve_PrecedenceMatchesLinux(
        string _name,
        string opacityEnv,
        string transparent,
        string? persisted,
        double wantOp,
        bool wantTrans)
    {
        var (op, translucent) = WindowOpacity.Resolve(Env(opacityEnv, transparent), persisted);
        Assert.Equal(wantOp, op);
        Assert.Equal(wantTrans, translucent);
    }

    [Fact]
    public void ReadPersisted_MissingFile_ReturnsNull()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("wo-missing");
            Assert.Null(WindowOpacity.ReadPersisted());
        }
    }

    [Fact]
    public void ReadPersisted_StringAndNumber_RoundTrip()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("wo-roundtrip");
            File.WriteAllText(home.Path("desktop-prefs.json"), """{"windowOpacity":"0.8"}""");
            Assert.Equal("0.8", WindowOpacity.ReadPersisted());

            File.WriteAllText(home.Path("desktop-prefs.json"), """{"windowOpacity":0.35}""");
            Assert.Equal("0.35", WindowOpacity.ReadPersisted());
        }
    }

    [Fact]
    public void ReadPersisted_MalformedOrAbsentKey_ReturnsNull()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("wo-bad");
            File.WriteAllText(home.Path("desktop-prefs.json"), "{ not json");
            Assert.Null(WindowOpacity.ReadPersisted());

            File.WriteAllText(home.Path("desktop-prefs.json"), """{"autostart":true}""");
            Assert.Null(WindowOpacity.ReadPersisted());
        }
    }

    [Fact]
    public void ReadPersisted_ExplicitPath_DoesNotRequireHomeEnv()
    {
        var dir = TestEnv.NewTempDir("wo-explicit");
        try
        {
            var path = Path.Combine(dir, "desktop-prefs.json");
            File.WriteAllText(path, """{"windowOpacity":"0.5"}""");
            Assert.Equal("0.5", WindowOpacity.ReadPersisted(path));
        }
        finally
        {
            TestEnv.TryDeleteDir(dir);
        }
    }

    [Theory]
    [InlineData("default_translucent_065_not_opaque", "", "", null, false, 0.65, true)]
    [InlineData("env_transparent_0_forces_opaque", "", "0", null, false, 1.0, false)]
    [InlineData("env_transparent_false_forces_opaque", "", "FALSE", null, false, 1.0, false)]
    [InlineData("reduce_transparency_forces_opaque", "", "", null, true, 1.0, false)]
    [InlineData("reduce_transparency_wins_over_low_env_opacity", "0.2", "", null, true, 1.0, false)]
    [InlineData("pref_1_forces_opaque", "", "", "1", false, 1.0, false)]
    [InlineData("env_opacity_1_forces_opaque", "1", "", null, false, 1.0, false)]
    [InlineData("env_opacity_override_respected", "0.3", "", null, false, 0.3, true)]
    [InlineData("env_opacity_zero_respected", "0", "", null, false, 0.0, true)]
    [InlineData("invalid_env_falls_to_pref", "nope", "", "0.4", false, 0.4, true)]
    [InlineData("invalid_env_and_pref_falls_to_default", "nope", "", "bogus", false, 0.65, true)]
    [InlineData("transparent_1_is_redundant_with_default_on", "", "1", null, false, 0.65, true)]
    public void ResolveDesktop_PrecedenceMatchesSpec(
        string _name,
        string opacityEnv,
        string transparentEnv,
        string? persisted,
        bool reduceTransparency,
        double wantOp,
        bool wantTrans)
    {
        var (op, translucent) = WindowOpacity.ResolveDesktop(
            Env(opacityEnv, transparentEnv), persisted, reduceTransparency);
        Assert.Equal(wantOp, op);
        Assert.Equal(wantTrans, translucent);
    }

    [Theory]
    [InlineData(0.5, 0.5)]
    [InlineData(0.0, 0.0)]
    [InlineData(1.0, 1.0)]
    [InlineData(1.5, 1.0)]
    [InlineData(-0.5, 0.0)]
    [InlineData(double.NaN, 0.0)]
    [InlineData(double.PositiveInfinity, 0.0)]
    [InlineData(double.NegativeInfinity, 0.0)]
    public void Clamp_MatchesLinuxClampOpacity(double raw, double want)
    {
        Assert.Equal(want, WindowOpacity.Clamp(raw));
    }

    private static void WithIsolatedRegistryRoot(Action<RegistryKey> body)
    {
        var relPath = $@"Software\SigmaShakeDesktopTests\{Guid.NewGuid():N}";
        using var baseKey = Registry.CurrentUser.CreateSubKey(relPath, writable: true);
        try
        {
            body(baseKey!);
        }
        finally
        {
            Registry.CurrentUser.DeleteSubKeyTree(relPath, throwOnMissingSubKey: false);
        }
    }

    [Fact]
    public void OsTransparencyDisabled_ValueZero_ReturnsTrue()
    {
        WithIsolatedRegistryRoot(baseKey =>
        {
            using (var personalize = baseKey.CreateSubKey(
                @"Software\Microsoft\Windows\CurrentVersion\Themes\Personalize", writable: true))
            {
                personalize!.SetValue("EnableTransparency", 0, RegistryValueKind.DWord);
            }

            Assert.True(WindowOpacity.OsTransparencyDisabled(() => baseKey));
        });
    }

    [Fact]
    public void OsTransparencyDisabled_ValueOne_ReturnsFalse()
    {
        WithIsolatedRegistryRoot(baseKey =>
        {
            using (var personalize = baseKey.CreateSubKey(
                @"Software\Microsoft\Windows\CurrentVersion\Themes\Personalize", writable: true))
            {
                personalize!.SetValue("EnableTransparency", 1, RegistryValueKind.DWord);
            }

            Assert.False(WindowOpacity.OsTransparencyDisabled(() => baseKey));
        });
    }

    [Fact]
    public void OsTransparencyDisabled_MissingKey_ReturnsFalse()
    {
        WithIsolatedRegistryRoot(baseKey =>
        {
            Assert.False(WindowOpacity.OsTransparencyDisabled(() => baseKey));
        });
    }

    [Fact]
    public void Persist_WritesWindowOpacity_RoundTripsViaReadPersisted()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("wo-persist-roundtrip");
            WindowOpacity.Persist(0.42);
            Assert.Equal("0.42", WindowOpacity.ReadPersisted());
        }
    }

    [Fact]
    public void Persist_ClampsOutOfRangeBeforeWriting()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("wo-persist-clamp");
            WindowOpacity.Persist(1.7);
            Assert.Equal("1", WindowOpacity.ReadPersisted());
        }
    }

    [Fact]
    public void Persist_MergesWithExistingKeys_DoesNotClobberAutostart()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("wo-persist-merge");
            File.WriteAllText(
                home.Path("desktop-prefs.json"),
                """{"autostart":true,"autostartNotified":true}""");

            WindowOpacity.Persist(0.3);

            var text = File.ReadAllText(home.Path("desktop-prefs.json"));
            using var doc = System.Text.Json.JsonDocument.Parse(text);
            Assert.True(doc.RootElement.GetProperty("autostart").GetBoolean());
            Assert.True(doc.RootElement.GetProperty("autostartNotified").GetBoolean());
            Assert.Equal(0.3, doc.RootElement.GetProperty("windowOpacity").GetDouble());
        }
    }

    [Fact]
    public void Persist_MalformedExistingFile_StartsFreshInsteadOfThrowing()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("wo-persist-malformed");
            File.WriteAllText(home.Path("desktop-prefs.json"), "{ not json");

            var ex = Record.Exception(() => WindowOpacity.Persist(0.55));
            Assert.Null(ex);
            Assert.Equal("0.55", WindowOpacity.ReadPersisted());
        }
    }
}
