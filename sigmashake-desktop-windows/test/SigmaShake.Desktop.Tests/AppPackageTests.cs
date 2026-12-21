using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Update;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class AppPackageTests
{
    [Fact]
    public void IsPackaged_IsFalse_InTheUnpackagedTestHost()
    {
        Assert.False(AppPackage.IsPackaged);
    }

    [Fact]
    public void IsPackaged_IsStable_AcrossRepeatedReads()
    {
        bool first = AppPackage.IsPackaged;
        bool second = AppPackage.IsPackaged;
        Assert.Equal(first, second);
    }

    [Fact]
    public void IsPackaged_False_MeansUpdaterWillStart_NotBeSkipped()
    {
        Assert.False(AppPackage.IsPackaged);

        var updater = new Updater(() => null, () => { });
        try
        {
            updater.Start();
        }
        finally
        {
            updater.Stop();
        }
    }
}
