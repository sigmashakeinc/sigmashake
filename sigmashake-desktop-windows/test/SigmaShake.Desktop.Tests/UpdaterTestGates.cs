using System.Threading.Tasks;
using SigmaShake.Desktop.Update;

namespace SigmaShake.Desktop.Tests;

internal static class UpdaterTestGates
{
    public static readonly ManifestGate AllowAll =
        (manifestBytes, version, fetchBytes) => Task.FromResult<string?>(null);
}
