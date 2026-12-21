using System;
using System.IO;
using System.Linq;
using System.Text.Json;
using System.Text.RegularExpressions;
using System.Xml.Linq;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class DependencyAuditTests
{
    private static string ProjectRoot()
    {
        var dir = AppContext.BaseDirectory;
        for (int i = 0; i < 12 && dir is not null; i++)
        {
            if (File.Exists(Path.Combine(dir, "SigmaShakeDesktop.sln")))
                return dir;
            dir = Path.GetDirectoryName(dir);
        }
        throw new InvalidOperationException(
            $"could not locate project root (SigmaShakeDesktop.sln) from {AppContext.BaseDirectory}");
    }

    private static string CsprojPath() =>
        Path.Combine(ProjectRoot(), "src", "SigmaShake.Desktop", "SigmaShake.Desktop.csproj");

    private static string SbomPath() => Path.Combine(ProjectRoot(), "sbom.spdx.json");

    private static (string include, string version)[] PackageReferences()
    {
        var doc = XDocument.Load(CsprojPath());
        return doc.Descendants("PackageReference")
            .Select(e => (
                include: (string?)e.Attribute("Include") ?? "",
                version: (string?)e.Attribute("Version") ?? ""))
            .ToArray();
    }

    [Fact]
    public void Csproj_HasTheExpectedRuntimePackageReferences()
    {
        var refs = PackageReferences();
        var ids = refs.Select(r => r.include).ToArray();

        Assert.Contains("Microsoft.Web.WebView2", ids);
        Assert.Contains("System.Management", ids);
    }

    [Theory]
    [InlineData("Microsoft.Web.WebView2")]
    [InlineData("System.Management")]
    public void Csproj_EveryPackageReference_IsExactPinned(string packageId)
    {
        var pkg = PackageReferences().SingleOrDefault(r => r.include == packageId);
        Assert.False(string.IsNullOrEmpty(pkg.include), $"{packageId} is not referenced");

        AssertExactPinned(packageId, pkg.version);
    }

    [Fact]
    public void Csproj_NoPackageReference_UsesAFloatingVersion()
    {
        foreach (var (include, version) in PackageReferences())
            AssertExactPinned(include, version);
    }

    private static void AssertExactPinned(string id, string version)
    {
        Assert.False(string.IsNullOrWhiteSpace(version), $"{id} has no Version (unpinned)");
        Assert.DoesNotContain("*", version);
        Assert.DoesNotContain("[", version);
        Assert.DoesNotContain("]", version);
        Assert.DoesNotContain("(", version);
        Assert.DoesNotContain(")", version);
        Assert.DoesNotContain(",", version);
        Assert.Matches(new Regex(@"^\d+\.\d+(\.\d+){0,2}([-+][0-9A-Za-z.\-]+)?$"), version);
    }

    [Fact]
    public void Sbom_DocumentNamespace_IsUnderTheRepositoryNotAProductHost()
    {
        using var doc = JsonDocument.Parse(File.ReadAllText(SbomPath()));
        var ns = doc.RootElement.GetProperty("documentNamespace").GetString();

        Assert.StartsWith("https://github.com/sigmashakeinc/sigmashake/", ns, StringComparison.Ordinal);
        Assert.DoesNotContain("sigmashake.com", ns, StringComparison.Ordinal);
    }

    [Fact]
    public void ReleaseScript_StampsASbomNamespace_UnderTheRepositoryNotAProductHost()
    {
        var script = File.ReadAllText(Path.Combine(ProjectRoot(), "build", "release.sh"));

        Assert.Contains("https://github.com/sigmashakeinc/sigmashake/spdx/desktop-windows/", script, StringComparison.Ordinal);
        Assert.DoesNotContain("sigmashake-desktop-windows.sigmashake.com", script, StringComparison.Ordinal);
    }

    [Fact]
    public void Sbom_EnumeratesTheSamePinnedVersions_AsTheCsproj()
    {
        using var doc = JsonDocument.Parse(File.ReadAllText(SbomPath()));
        var packages = doc.RootElement.GetProperty("packages");

        foreach (var (id, version) in PackageReferences())
        {
            var match = packages.EnumerateArray().FirstOrDefault(p =>
                p.TryGetProperty("name", out var n) &&
                n.ValueKind == JsonValueKind.String &&
                string.Equals(n.GetString(), id, StringComparison.Ordinal));

            Assert.True(match.ValueKind == JsonValueKind.Object,
                $"SBOM is missing a package record for csproj dependency '{id}'");
            var sbomVersion = match.GetProperty("versionInfo").GetString();
            Assert.Equal(version, sbomVersion);
        }
    }

    [Fact]
    public void Sbom_EveryPackage_HasAVersionAndDownloadLocation()
    {
        using var doc = JsonDocument.Parse(File.ReadAllText(SbomPath()));
        foreach (var p in doc.RootElement.GetProperty("packages").EnumerateArray())
        {
            Assert.True(p.TryGetProperty("versionInfo", out var v) &&
                        v.ValueKind == JsonValueKind.String &&
                        !string.IsNullOrWhiteSpace(v.GetString()),
                "an SBOM package is missing versionInfo");
            Assert.True(p.TryGetProperty("downloadLocation", out var d) &&
                        d.ValueKind == JsonValueKind.String &&
                        !string.IsNullOrWhiteSpace(d.GetString()),
                "an SBOM package is missing downloadLocation");
        }
    }

    [Fact]
    public void Sbom_NoSupplierRecord_ClaimsIncorporation()
    {
        var text = File.ReadAllText(SbomPath());
        foreach (var bad in new[]
                 {
                     "SigmaShake, Inc", "SigmaShake Inc", "Sigma Shake, Inc",
                     "Incorporated", " Inc.", "Corp.", "LLC", "C-Corp",
                 })
        {
            Assert.DoesNotContain(bad, text, StringComparison.OrdinalIgnoreCase);
        }
    }

    [Fact]
    public void Sbom_DescribesThisProject_AsTheRootPackage()
    {
        using var doc = JsonDocument.Parse(File.ReadAllText(SbomPath()));
        var root = doc.RootElement;
        Assert.Equal("sigmashake-desktop-windows", root.GetProperty("name").GetString());

        var describes = root.GetProperty("relationships").EnumerateArray()
            .FirstOrDefault(r => r.GetProperty("relationshipType").GetString() == "DESCRIBES");
        Assert.True(describes.ValueKind == JsonValueKind.Object, "SBOM has no DESCRIBES relationship");
        Assert.Equal("SPDXRef-Package-sigmashake-desktop-windows",
            describes.GetProperty("relatedSpdxElement").GetString());
    }
}
