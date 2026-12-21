using System.IO;
using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class PathsTests
{
    private static readonly string[] HomeVars =
        { "SIGMASHAKE_HOME", "SIGMASHAKE_DIR", "HOME", "USERPROFILE" };

    [Fact]
    public void SigmashakeHome_HonorsSigmashakeHomeOverride_Verbatim()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope(HomeVars);
            var custom = TestEnv.NewTempDir("home-explicit");
            try
            {
                env.Set("SIGMASHAKE_HOME", custom);
                env.Set("SIGMASHAKE_DIR", null);

                Assert.Equal(custom, Paths.SigmashakeHome());
            }
            finally
            {
                TestEnv.TryDeleteDir(custom);
            }
        }
    }

    [Fact]
    public void SigmashakeHome_FallsBackToSigmashakeDir_WhenHomeUnset()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope(HomeVars);
            var legacy = TestEnv.NewTempDir("home-legacy");
            try
            {
                env.Set("SIGMASHAKE_HOME", null);
                env.Set("SIGMASHAKE_DIR", legacy);

                Assert.Equal(legacy, Paths.SigmashakeHome());
            }
            finally
            {
                TestEnv.TryDeleteDir(legacy);
            }
        }
    }

    [Fact]
    public void SigmashakeHome_IgnoresBlankOverride_AndAppendsDotSigmashake()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope(HomeVars);
            var homeBase = TestEnv.NewTempDir("home-base");
            try
            {
                env.Set("SIGMASHAKE_HOME", "   ");
                env.Set("SIGMASHAKE_DIR", "");
                env.Set("HOME", homeBase);

                var expected = Path.Combine(homeBase, ".sigmashake");
                Assert.Equal(expected, Paths.SigmashakeHome());
            }
            finally
            {
                TestEnv.TryDeleteDir(homeBase);
            }
        }
    }

    [Fact]
    public void SigmashakeHome_PrefersHomeOverUserProfile()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope(HomeVars);
            var home = TestEnv.NewTempDir("home-h");
            var profile = TestEnv.NewTempDir("home-up");
            try
            {
                env.Set("SIGMASHAKE_HOME", null);
                env.Set("SIGMASHAKE_DIR", null);
                env.Set("HOME", home);
                env.Set("USERPROFILE", profile);

                Assert.Equal(Path.Combine(home, ".sigmashake"), Paths.SigmashakeHome());
            }
            finally
            {
                TestEnv.TryDeleteDir(home);
                TestEnv.TryDeleteDir(profile);
            }
        }
    }

    [Fact]
    public void SigmashakeHome_FallsBackToUserProfile_WhenHomeUnset()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope(HomeVars);
            var profile = TestEnv.NewTempDir("home-up2");
            try
            {
                env.Set("SIGMASHAKE_HOME", null);
                env.Set("SIGMASHAKE_DIR", null);
                env.Set("HOME", null);
                env.Set("USERPROFILE", profile);

                Assert.Equal(Path.Combine(profile, ".sigmashake"), Paths.SigmashakeHome());
            }
            finally
            {
                TestEnv.TryDeleteDir(profile);
            }
        }
    }
}
