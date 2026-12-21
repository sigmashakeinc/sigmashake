using System;
using System.Collections.Generic;
using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class SsgEnvLaneTests
{

    [Fact]
    public void SsgEnv_StoreLane_CarriesSsgMas()
    {
        lock (TestEnv.EnvGate)
        {
            var env = SsgPath.SsgEnv(storeLane: true);

            Assert.Equal("1", env["SSG_MAS"]);
            Assert.Equal("1", env["SSG_DESKTOP"]);
            Assert.Equal("csharp-winforms", env["SSG_DESKTOP_VARIANT"]);
        }
    }

    [Fact]
    public void SsgEnv_NonStoreLane_OmitsSsgMas()
    {
        lock (TestEnv.EnvGate)
        {
            using var scope = new EnvScope("SSG_MAS");
            scope.Set("SSG_MAS", null);

            var env = SsgPath.SsgEnv(storeLane: false);

            Assert.False(env.ContainsKey("SSG_MAS"));
            Assert.Equal("1", env["SSG_DESKTOP"]);
            Assert.Equal("csharp-winforms", env["SSG_DESKTOP_VARIANT"]);
        }
    }

    [Fact]
    public void SsgEnv_StoreLane_PreservesExistingEnvironment()
    {
        lock (TestEnv.EnvGate)
        {
            using var scope = new EnvScope("SSD_STORE_TEST_MARKER");
            var marker = Guid.NewGuid().ToString("N");
            scope.Set("SSD_STORE_TEST_MARKER", marker);

            var env = SsgPath.SsgEnv(storeLane: true);

            Assert.Equal(marker, env["SSD_STORE_TEST_MARKER"]);
        }
    }
}
