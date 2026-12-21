using Microsoft.Win32;

namespace SigmaShake.Desktop.Integration;

internal static class RegistryHive
{
    internal static Func<RegistryKey> CurrentUser = () => Registry.CurrentUser;
}
