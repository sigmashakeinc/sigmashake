#nullable enable

using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Text.Json;

using Microsoft.Win32;

using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Rpc;
using SigmaShake.Desktop.Ui;

using Xunit;

using RegistryHive = SigmaShake.Desktop.Integration.RegistryHive;

namespace SigmaShake.Desktop.Tests;

public sealed class AuthenticodeVerifierTests
{
    private static string SignedFile => typeof(object).Assembly.Location;

    private static string UnsignedFile => typeof(AuthenticodeVerifierTests).Assembly.Location;

    [Fact]
    public void Verify_UnsignedFile_IsRefused_WithNoSignatureResult()
    {
        var result = AuthenticodeVerifier.Verify(UnsignedFile);

        Assert.False(result.Trusted);
        Assert.Equal(AuthenticodeVerifier.TrustENoSignature, result.Hresult);
        Assert.Contains("no embedded signature", result.Reason);
    }

    [Fact]
    public void Verify_UnsignedTempExe_IsRefused()
    {
        var dir = TestEnv.NewTempDir("authn-unsigned");
        try
        {
            var exe = Path.Combine(dir, "unsigned.exe");
            File.Copy(UnsignedFile, exe);

            Assert.False(AuthenticodeVerifier.Verify(exe).Trusted);
            Assert.False(AuthenticodeVerifier.IsInstallerTrusted(exe, _ => { }));
        }
        finally
        {
            TestEnv.TryDeleteDir(dir);
        }
    }

    [Fact]
    public void Verify_EmbeddedSignedFile_IsTrusted()
    {
        Assert.True(
            PeSubsystem.HasCertificateTable(SignedFile),
            "the runtime library of this host must carry an embedded signature");

        var result = AuthenticodeVerifier.Verify(SignedFile);

        Assert.True(result.Trusted, result.Reason);
        Assert.Equal(0, result.Hresult);
    }

    [Fact]
    public void Verify_CopyOfSignedFile_KeepsItsSignature()
    {
        var dir = TestEnv.NewTempDir("authn-copy");
        try
        {
            var copy = Path.Combine(dir, "signed-copy.dll");
            File.Copy(SignedFile, copy);

            Assert.True(AuthenticodeVerifier.Verify(copy).Trusted);
        }
        finally
        {
            TestEnv.TryDeleteDir(dir);
        }
    }

    [Fact]
    public void Verify_FileWithOnlyACatalogSignature_IsRefused()
    {
        var notepad = Path.Combine(Environment.SystemDirectory, "notepad.exe");
        if (!File.Exists(notepad) || PeSubsystem.HasCertificateTable(notepad))
        {
            return;
        }

        Assert.False(AuthenticodeVerifier.Verify(notepad).Trusted);
    }

    [Fact]
    public void Verify_BrokenCertificateTable_IsRefused_WhereThePresenceCheckAcceptedIt()
    {
        var dir = TestEnv.NewTempDir("authn-junk");
        try
        {
            var junk = Path.Combine(dir, "junk.exe");
            File.WriteAllBytes(junk, TestEnv.BuildPe(0x20b, 2, certTableSize: 64));

            Assert.True(PeSubsystem.HasCertificateTable(junk), "the old presence check accepts this file");
            Assert.False(AuthenticodeVerifier.Verify(junk).Trusted);
            Assert.False(AuthenticodeVerifier.IsInstallerTrusted(junk, _ => { }));
        }
        finally
        {
            TestEnv.TryDeleteDir(dir);
        }
    }

    [Theory]
    [InlineData(null)]
    [InlineData("")]
    [InlineData("   ")]
    public void Verify_BlankPath_IsRefused(string? path)
    {
        var result = AuthenticodeVerifier.Verify(path!);

        Assert.False(result.Trusted);
        Assert.Equal(AuthenticodeVerifier.FileNotFound, result.Hresult);
    }

    [Fact]
    public void Verify_MissingFile_IsRefused()
    {
        var result = AuthenticodeVerifier.Verify(Path.Combine(Path.GetTempPath(), $"no-such-{Guid.NewGuid():N}.exe"));

        Assert.False(result.Trusted);
        Assert.Contains("does not exist", result.Reason);
    }

    private static T WithNative<T>(Func<string, RevocationPolicy, int> native, Func<T> body)
    {
        using (TestEnv.EnterGate())
        {
            var saved = AuthenticodeVerifier.Native;
            AuthenticodeVerifier.Native = native;
            try
            {
                return body();
            }
            finally
            {
                AuthenticodeVerifier.Native = saved;
            }
        }
    }

    [Fact]
    public void Verify_PassesTheRevocationPolicyToTheNativeCall()
    {
        var seen = new List<RevocationPolicy>();
        WithNative(
            (_, policy) =>
            {
                seen.Add(policy);
                return 0;
            },
            () =>
            {
                AuthenticodeVerifier.Verify(SignedFile);
                AuthenticodeVerifier.Verify(SignedFile, RevocationPolicy.WholeChain);
                return 0;
            });

        Assert.Equal(new[] { RevocationPolicy.None, RevocationPolicy.WholeChain }, seen);
    }

    [Theory]
    [InlineData(typeof(DllNotFoundException))]
    [InlineData(typeof(EntryPointNotFoundException))]
    public void Verify_WhenTheNativeLibraryIsMissing_FailsClosed(Type exceptionType)
    {
        var result = WithNative(
            (_, _) => throw (Exception)Activator.CreateInstance(exceptionType)!,
            () => AuthenticodeVerifier.Verify(SignedFile));

        Assert.False(result.Trusted);
        Assert.Contains("not available", result.Reason);
    }

    [Theory]
    [InlineData(unchecked((int)0x800B0100), "no embedded signature")]
    [InlineData(unchecked((int)0x800B0004), "not trusted")]
    [InlineData(unchecked((int)0x80096010), "bad digest")]
    [InlineData(unchecked((int)0x800B010C), "revoked")]
    [InlineData(unchecked((int)0x800B0101), "expired")]
    [InlineData(unchecked((int)0x800B0109), "root")]
    [InlineData(unchecked((int)0x80092012), "no revocation check")]
    [InlineData(unchecked((int)0x80092013), "offline")]
    [InlineData(unchecked((int)0x80070002), "does not exist")]
    [InlineData(unchecked((int)0x80004005), "0x80004005")]
    public void Describe_NamesTheResult(int hr, string expected)
    {
        Assert.Contains(expected, AuthenticodeVerifier.Describe(hr));
    }

    [Theory]
    [InlineData(0, true)]
    [InlineData(unchecked((int)0x80092013), true)]
    [InlineData(unchecked((int)0x80092012), true)]
    [InlineData(unchecked((int)0x800B010C), false)]
    [InlineData(unchecked((int)0x80096010), false)]
    [InlineData(unchecked((int)0x800B0109), false)]
    public void IsInstallerTrusted_MapsTheNativeResult(int hr, bool expected)
    {
        var log = new List<string>();

        var trusted = WithNative((_, _) => hr, () => AuthenticodeVerifier.IsInstallerTrusted(SignedFile, log.Add));

        Assert.Equal(expected, trusted);
        if (!expected)
        {
            Assert.Contains(log, l => l.Contains("refused"));
        }
    }

    [Fact]
    public void IsInstallerTrusted_UsesTheWholeChainRevocationPolicy()
    {
        RevocationPolicy? seen = null;

        WithNative(
            (_, policy) =>
            {
                seen = policy;
                return 0;
            },
            () => AuthenticodeVerifier.IsInstallerTrusted(SignedFile, _ => { }));

        Assert.Equal(RevocationPolicy.WholeChain, seen);
    }

    [Fact]
    public void IsInstallerTrusted_NoCertificateTable_IsRefusedBeforeTheNativeCall()
    {
        var native = 0;
        var trusted = WithNative(
            (_, _) =>
            {
                native++;
                return 0;
            },
            () => AuthenticodeVerifier.IsInstallerTrusted(UnsignedFile, _ => { }));

        Assert.False(trusted);
        Assert.Equal(0, native);
    }

    [Fact]
    public void IsInstallerTrusted_DefaultLogger_WritesToTheShellLog()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("authn-log");

            Assert.False(AuthenticodeVerifier.IsInstallerTrusted(UnsignedFile));
        }
    }

    private static string MakeBundle(string dir, string ssgSource)
    {
        var binaries = Path.Combine(dir, "binaries");
        Directory.CreateDirectory(binaries);
        var ssg = Path.Combine(binaries, "ssg.exe");
        File.Copy(ssgSource, ssg);
        return ssg;
    }

    [Fact]
    public void CheckBundledSsg_SignedShell_UnsignedBundledSsg_IsRefused()
    {
        var dir = TestEnv.NewTempDir("authn-bundle-bad");
        try
        {
            var ssg = MakeBundle(dir, UnsignedFile);

            var refusal = AuthenticodeVerifier.CheckBundledSsg(ssg, dir, SignedFile);

            Assert.NotNull(refusal);
            Assert.Contains("no valid signature", refusal);
            Assert.Contains("no embedded signature", refusal);
        }
        finally
        {
            TestEnv.TryDeleteDir(dir);
        }
    }

    [Fact]
    public void CheckBundledSsg_SignedShell_SignedBundledSsg_IsAllowed()
    {
        var dir = TestEnv.NewTempDir("authn-bundle-good");
        try
        {
            var ssg = MakeBundle(dir, SignedFile);

            Assert.Null(AuthenticodeVerifier.CheckBundledSsg(ssg, dir, SignedFile));
        }
        finally
        {
            TestEnv.TryDeleteDir(dir);
        }
    }

    [Fact]
    public void CheckBundledSsg_UnsignedShell_DevelopmentBuild_IsAllowed()
    {
        var dir = TestEnv.NewTempDir("authn-bundle-dev");
        try
        {
            var ssg = MakeBundle(dir, UnsignedFile);

            Assert.Null(AuthenticodeVerifier.CheckBundledSsg(ssg, dir, UnsignedFile));
        }
        finally
        {
            TestEnv.TryDeleteDir(dir);
        }
    }

    [Fact]
    public void CheckBundledSsg_SsgOutsideTheBundle_IsTheChoiceOfTheUser()
    {
        var dir = TestEnv.NewTempDir("authn-bundle-out");
        try
        {
            var elsewhere = Path.Combine(dir, "elsewhere");
            Directory.CreateDirectory(elsewhere);
            var ssg = Path.Combine(elsewhere, "ssg.exe");
            File.Copy(UnsignedFile, ssg);

            Assert.Null(AuthenticodeVerifier.CheckBundledSsg(ssg, dir, SignedFile));
        }
        finally
        {
            TestEnv.TryDeleteDir(dir);
        }
    }

    [Fact]
    public void CheckBundledSsg_SiblingFolderWithTheSamePrefix_IsNotTheBundle()
    {
        var dir = TestEnv.NewTempDir("authn-bundle-prefix");
        try
        {
            var sibling = Path.Combine(dir, "binaries-other");
            Directory.CreateDirectory(sibling);
            var ssg = Path.Combine(sibling, "ssg.exe");
            File.Copy(UnsignedFile, ssg);

            Assert.Null(AuthenticodeVerifier.CheckBundledSsg(ssg, dir, SignedFile));
        }
        finally
        {
            TestEnv.TryDeleteDir(dir);
        }
    }

    [Theory]
    [InlineData(null, "x")]
    [InlineData("", "x")]
    [InlineData("x", null)]
    [InlineData("x", "")]
    public void CheckBundledSsg_MissingInput_NeverBlocks(string? ssg, string? shell)
    {
        Assert.Null(AuthenticodeVerifier.CheckBundledSsg(ssg, AppContext.BaseDirectory, shell));
    }
}

public sealed class DuplicateInstallDetectorTests
{
    private const string Running = @"C:\Users\u\AppData\Local\Programs\SigmaShakeDesktop\SigmaShakeDesktop.exe";

    private static DuplicateInstallDetector.Env Env(
        string running = Running,
        IReadOnlyList<DuplicateInstallDetector.ArpEntry>? arp = null,
        IReadOnlyList<string>? folders = null,
        IReadOnlyList<DuplicateInstallDetector.PackageEntry>? packages = null,
        IReadOnlyList<string>? pathDirs = null,
        IReadOnlyList<string>? ownSsg = null,
        string[]? existing = null)
    {
        var files = new HashSet<string>(existing ?? Array.Empty<string>(), StringComparer.OrdinalIgnoreCase);
        return new DuplicateInstallDetector.Env(
            running,
            arp ?? Array.Empty<DuplicateInstallDetector.ArpEntry>(),
            folders ?? Array.Empty<string>(),
            packages ?? Array.Empty<DuplicateInstallDetector.PackageEntry>(),
            pathDirs ?? Array.Empty<string>(),
            ownSsg ?? Array.Empty<string>(),
            files.Contains,
            _ => "9.9.9");
    }

    [Fact]
    public void Scan_NothingElse_ReturnsEmpty()
    {
        Assert.Empty(DuplicateInstallDetector.Scan(Env()));
    }

    [Fact]
    public void Scan_RunningInstallIsNeverAduplicateOfItself()
    {
        var env = Env(
            arp: new[] { new DuplicateInstallDetector.ArpEntry(false, @"C:\Users\u\AppData\Local\Programs\SigmaShakeDesktop\", "1.0.22") },
            folders: new[] { @"C:\Users\u\AppData\Local\Programs\SigmaShakeDesktop" },
            existing: new[] { Running });

        Assert.Empty(DuplicateInstallDetector.Scan(env));
    }

    [Fact]
    public void Scan_PerUserAndPerMachineInstalls_AreFoundAndTyped()
    {
        var machine = @"C:\Program Files\SigmaShakeDesktop";
        var other = @"D:\Tools\SigmaShake";
        var env = Env(
            arp: new[]
            {
                new DuplicateInstallDetector.ArpEntry(true, machine, "1.0.10"),
                new DuplicateInstallDetector.ArpEntry(false, other, "1.0.11"),
            },
            existing: new[] { Path.Combine(machine, "SigmaShakeDesktop.exe"), Path.Combine(other, "SigmaShakeDesktop.exe") });

        var found = DuplicateInstallDetector.Scan(env);

        Assert.Equal(2, found.Count);
        Assert.Equal(DuplicateInstallDetector.Kind.InstallerPerUser, found[0].Kind);
        Assert.Equal("1.0.11", found[0].Version);
        Assert.Equal(DuplicateInstallDetector.Kind.InstallerPerMachine, found[1].Kind);
        Assert.Equal("1.0.10", found[1].Version);
    }

    [Fact]
    public void Scan_ArpEntryWhoseProgramIsGone_IsNotAnInstall()
    {
        var env = Env(arp: new[] { new DuplicateInstallDetector.ArpEntry(false, @"D:\gone", "1.0.0") });

        Assert.Empty(DuplicateInstallDetector.Scan(env));
    }

    [Fact]
    public void Scan_StorePackage_IsFound_ButNotWhenTheRunningProgramIsInsideIt()
    {
        var pkg = @"C:\Program Files\WindowsApps\SigmaShake.SigmaShakeDesktop_1.0.0.0_x64__abc";
        var packages = new[]
        {
            new DuplicateInstallDetector.PackageEntry("SigmaShake.SigmaShakeDesktop", pkg, "1.0.0"),
            new DuplicateInstallDetector.PackageEntry("SigmaShake.SigmaShakeDesktop", "", "1.0.1"),
        };

        var foundFromDirect = DuplicateInstallDetector.Scan(Env(packages: packages));
        var foundFromInside = DuplicateInstallDetector.Scan(Env(running: Path.Combine(pkg, "SigmaShakeDesktop.exe"), packages: packages));

        var one = Assert.Single(foundFromDirect);
        Assert.Equal(DuplicateInstallDetector.Kind.Package, one.Kind);
        Assert.Empty(foundFromInside);
    }

    [Fact]
    public void Scan_KnownFolders_AreFound_AndEachProgramShowsOnce()
    {
        var folder = @"C:\Program Files\SigmaShakeDesktop";
        var exe = Path.Combine(folder, "SigmaShakeDesktop.exe");
        var env = Env(
            arp: new[] { new DuplicateInstallDetector.ArpEntry(true, folder, "1.0.5") },
            folders: new[] { folder, folder.ToUpperInvariant() },
            existing: new[] { exe });

        var found = DuplicateInstallDetector.Scan(env);

        var one = Assert.Single(found);
        Assert.Equal(DuplicateInstallDetector.Kind.InstallerPerMachine, one.Kind);
    }

    [Fact]
    public void Scan_KnownFolderWithoutArp_IsAFolderInstall_WithTheFileVersion()
    {
        var folder = @"E:\portable\SigmaShakeDesktop";
        var env = Env(folders: new[] { folder }, existing: new[] { Path.Combine(folder, "SigmaShakeDesktop.exe") });

        var one = Assert.Single(DuplicateInstallDetector.Scan(env));

        Assert.Equal(DuplicateInstallDetector.Kind.Folder, one.Kind);
        Assert.Equal("9.9.9", one.Version);
    }

    [Fact]
    public void Scan_StraySsgOnThePath_IsFound_ButTheOwnSsgIsNot()
    {
        var own = @"C:\Users\u\AppData\Local\Programs\SigmaShakeDesktop\binaries";
        var cache = @"C:\Users\u\.sigmashake\bin";
        var stray = @"C:\Tools\ssg";
        var env = Env(
            pathDirs: new[] { own + "\\", "\"" + cache + "\"", stray, "", "   ", @"C:\Windows" },
            ownSsg: new[] { own, cache },
            existing: new[] { Path.Combine(own, "ssg.exe"), Path.Combine(cache, "ssg.exe"), Path.Combine(stray, "ssg.exe") });

        var one = Assert.Single(DuplicateInstallDetector.Scan(env));

        Assert.Equal(DuplicateInstallDetector.Kind.SsgCli, one.Kind);
        Assert.Equal(Path.Combine(stray, "ssg.exe"), one.Path);
    }

    [Fact]
    public void Scan_OrderIsFixed_ByKindThenPath()
    {
        var env = Env(
            pathDirs: new[] { @"C:\b", @"C:\a" },
            folders: new[] { @"D:\z", @"D:\y" },
            existing: new[]
            {
                @"C:\b\ssg.exe", @"C:\a\ssg.exe",
                @"D:\z\SigmaShakeDesktop.exe", @"D:\y\SigmaShakeDesktop.exe",
            });

        var found = DuplicateInstallDetector.Scan(env);

        Assert.Equal(
            new[] { @"D:\y\SigmaShakeDesktop.exe", @"D:\z\SigmaShakeDesktop.exe", @"C:\a\ssg.exe", @"C:\b\ssg.exe" },
            found.Select(f => f.Path).ToArray());
    }

    [Fact]
    public void Scan_RunningProgramWithNoPath_StillScans()
    {
        var env = Env(running: "", folders: new[] { @"D:\x" }, existing: new[] { @"D:\x\SigmaShakeDesktop.exe" });

        Assert.Single(DuplicateInstallDetector.Scan(env));
    }

    [Fact]
    public void NoticeBody_ListsEveryInstall_AndNeverOffersToDeleteAnything()
    {
        var body = DuplicateInstallDetector.NoticeBody(new[]
        {
            new DuplicateInstallDetector.Found(@"C:\a\SigmaShakeDesktop.exe", DuplicateInstallDetector.Kind.InstallerPerUser, "1.0.1"),
            new DuplicateInstallDetector.Found(@"C:\b\ssg.exe", DuplicateInstallDetector.Kind.SsgCli, "2.0.0"),
        });

        Assert.Contains("Found 2 other SigmaShake installs", body);
        Assert.Contains(@"v1.0.1 (per-user installer) at C:\a\SigmaShakeDesktop.exe", body);
        Assert.Contains(@"v2.0.0 (separate ssg command) at C:\b\ssg.exe", body);
        Assert.Contains("Remove the extras in Settings, Apps", body);
        Assert.All(body, c => Assert.True(c < 128, "the notice is ASCII"));
    }

    [Theory]
    [InlineData("InstallerPerMachine", "per-machine installer")]
    [InlineData("Package", "Store package")]
    [InlineData("Folder", "program folder")]
    public void NoticeBody_NamesTheKind_AndUsesTheSingular(string kindName, string text)
    {
        var kind = Enum.Parse<DuplicateInstallDetector.Kind>(kindName);
        var body = DuplicateInstallDetector.NoticeBody(new[] { new DuplicateInstallDetector.Found(@"C:\a\x.exe", kind, "1") });

        Assert.Contains(text, body);
        Assert.Contains("Found 1 other SigmaShake install:", body);
    }

    private static DuplicateInstallDetector.Found F(string path, DuplicateInstallDetector.Kind kind = DuplicateInstallDetector.Kind.Folder) =>
        new(path, kind, "1.0.0");

    [Fact]
    public void Signature_SameListInAnyOrder_IsTheSame_AndAChangeIsNot()
    {
        var a = DuplicateInstallDetector.Signature(new[] { F(@"C:\a\x.exe"), F(@"C:\b\x.exe") });
        var b = DuplicateInstallDetector.Signature(new[] { F(@"C:\B\x.exe"), F(@"C:\a\x.exe") });
        var c = DuplicateInstallDetector.Signature(new[] { F(@"C:\a\x.exe") });

        Assert.Equal(a, b);
        Assert.NotEqual(a, c);
        Assert.Equal(16, a.Length);
    }

    [Fact]
    public void ShouldNotify_OnceForEachChangeOfTheList()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("dup-dedup");
            var one = new[] { F(@"C:\a\x.exe") };
            var two = new[] { F(@"C:\a\x.exe"), F(@"C:\b\x.exe") };

            Assert.False(DuplicateInstallDetector.ShouldNotify(Array.Empty<DuplicateInstallDetector.Found>()));
            Assert.True(DuplicateInstallDetector.ShouldNotify(one));
            Assert.False(DuplicateInstallDetector.ShouldNotify(one));
            Assert.True(DuplicateInstallDetector.ShouldNotify(two));
            Assert.False(DuplicateInstallDetector.ShouldNotify(two));
            Assert.True(DuplicateInstallDetector.ShouldNotify(one));
        }
    }

    [Fact]
    public void ShouldNotify_UnreadableState_ShowsTheNoticeAgain()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("dup-dedup-bad");
            File.WriteAllText(home.Path("duplicate-install.json"), "{ not json");

            Assert.True(DuplicateInstallDetector.ShouldNotify(new[] { F(@"C:\a\x.exe") }));
        }
    }

    [Fact]
    public void ShouldNotify_StateFileIsADirectory_DoesNotThrow()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("dup-dedup-dir");
            Directory.CreateDirectory(home.Path("duplicate-install.json"));

            Assert.True(DuplicateInstallDetector.ShouldNotify(new[] { F(@"C:\a\x.exe") }));
        }
    }

    [Fact]
    public void Check_ShowsOneNotification_ThenStaysQuietForTheSameList()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("dup-check");
            var shown = new List<string>();
            var log = new List<string>();
            IReadOnlyList<DuplicateInstallDetector.Found> list = new[] { F(@"C:\a\x.exe") };

            DuplicateInstallDetector.Check(() => list, shown.Add, log.Add);
            DuplicateInstallDetector.Check(() => list, shown.Add, log.Add);

            Assert.Single(shown);
            Assert.Equal(2, log.Count(l => l.StartsWith("duplicate-install: Found 1 other")));
        }
    }

    [Fact]
    public void Check_NoOtherInstall_WritesNothing()
    {
        var shown = new List<string>();
        var log = new List<string>();

        DuplicateInstallDetector.Check(() => Array.Empty<DuplicateInstallDetector.Found>(), shown.Add, log.Add);

        Assert.Empty(shown);
        Assert.Empty(log);
    }

    [Fact]
    public void Check_ScanThrows_IsLogged_NotRaised()
    {
        var log = new List<string>();

        DuplicateInstallDetector.Check(() => throw new InvalidOperationException("boom"), _ => { }, log.Add);

        Assert.Contains(log, l => l.Contains("the check failed: boom"));
    }

    [Fact]
    public void ReadArp_ReadsOnlyTheEntriesOfTheProduct()
    {
        var rel = $@"Software\SigmaShakeDesktopTests\{Guid.NewGuid():N}";
        using var root = Registry.CurrentUser.CreateSubKey(rel, writable: true)!;
        try
        {
            void Entry(string name, string? display, string? location, string? version)
            {
                using var k = root.CreateSubKey($@"{DuplicateInstallDetector.UninstallSubKey}\{name}", writable: true)!;
                if (display is not null) k.SetValue("DisplayName", display);
                if (location is not null) k.SetValue("InstallLocation", location);
                if (version is not null) k.SetValue("DisplayVersion", version);
            }

            Entry("SigmaShake.Desktop", "SigmaShake Desktop", "\"C:\\Apps\\Desk\"", "1.2.3");
            Entry("NoVersion", "SigmaShake Desktop", "C:\\Apps\\NoVersion", null);
            Entry("NoLocation", "SigmaShake Desktop", null, "1.0");
            Entry("Other", "Another App", "C:\\Apps\\Other", "1.0");
            Entry("NoName", null, "C:\\Apps\\NoName", "1.0");

            var found = DuplicateInstallDetector.ReadArp(root, DuplicateInstallDetector.UninstallSubKey, perMachine: true);

            Assert.Equal(2, found.Count);
            Assert.All(found, e => Assert.True(e.PerMachine));
            Assert.Contains(found, e => e.InstallLocation == @"C:\Apps\Desk" && e.Version == "1.2.3");
            Assert.Contains(found, e => e.InstallLocation == @"C:\Apps\NoVersion" && e.Version == "?");
        }
        finally
        {
            Registry.CurrentUser.DeleteSubKeyTree(rel, throwOnMissingSubKey: false);
        }
    }

    [Fact]
    public void ReadArp_MissingKey_ReturnsEmpty()
    {
        Assert.Empty(DuplicateInstallDetector.ReadArp(Registry.CurrentUser, @"Software\SigmaShakeDesktopTests\no-such-key", perMachine: false));
    }

    [Fact]
    public void ReadArp_ADisposedRoot_IsAProgrammingError_NotHidden()
    {
        var closed = Registry.CurrentUser.CreateSubKey($@"Software\SigmaShakeDesktopTests\{Guid.NewGuid():N}")!;
        var path = closed.Name["HKEY_CURRENT_USER\\".Length..];
        closed.Dispose();
        try
        {
            Assert.Throws<ObjectDisposedException>(() =>
                DuplicateInstallDetector.ReadArp(closed, DuplicateInstallDetector.UninstallSubKey, perMachine: false));
        }
        finally
        {
            Registry.CurrentUser.DeleteSubKeyTree(path, throwOnMissingSubKey: false);
        }
    }

    [Theory]
    [InlineData("SigmaShake.SigmaShakeDesktop", true)]
    [InlineData("sigmashake.desktop", true)]
    [InlineData("SigmaShake.Terminal", false)]
    [InlineData("Contoso.Desktop", false)]
    [InlineData("", false)]
    [InlineData(null, false)]
    public void IsProductPackageName_MatchesTheStoreIdentity(string? name, bool expected)
    {
        Assert.Equal(expected, DuplicateInstallDetector.IsProductPackageName(name));
    }

    [Fact]
    public void DefaultEnv_ReadsTheRealSystem_AndTheRunningInstallIsNotItsOwnDuplicate()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("dup-real");

            var env = DuplicateInstallDetector.DefaultEnv();

            Assert.False(string.IsNullOrEmpty(env.RunningExe));
            Assert.Equal(2, env.OwnSsgDirs.Count(d => d.EndsWith("binaries") || d.EndsWith("bin")));
            Assert.DoesNotContain(
                DuplicateInstallDetector.Scan(env),
                f => string.Equals(f.Path, env.RunningExe, StringComparison.OrdinalIgnoreCase));
        }
    }

    [Fact]
    public void ScanRunningInstall_NeverThrows()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("dup-real2");

            Assert.NotNull(DuplicateInstallDetector.ScanRunningInstall());
        }
    }
}

public sealed class ReadOnlyVolumeGuardTests
{
    private static Func<string, string?> NoEnv => _ => null;

    [Fact]
    public void Decide_Matrix()
    {
        Assert.Equal(
            ReadOnlyVolumeGuard.Verdict.Allow,
            ReadOnlyVolumeGuard.Decide(@"C:\a\x.exe", false, NoEnv, _ => false));
        Assert.Equal(
            ReadOnlyVolumeGuard.Verdict.Block,
            ReadOnlyVolumeGuard.Decide(@"D:\a\x.exe", false, NoEnv, _ => true));
        Assert.Equal(
            ReadOnlyVolumeGuard.Verdict.Allow,
            ReadOnlyVolumeGuard.Decide(@"D:\a\x.exe", true, NoEnv, _ => throw new InvalidOperationException("must not probe")));
    }

    [Fact]
    public void Decide_OverrideVariable_AllowsOnlyWhenItIsOne()
    {
        Func<string, string?> Env(string? v) => name => name == ReadOnlyVolumeGuard.OverrideEnvVar ? v : null;

        Assert.Equal(
            ReadOnlyVolumeGuard.Verdict.AllowOverride,
            ReadOnlyVolumeGuard.Decide(@"D:\x.exe", false, Env("1"), _ => true));
        Assert.Equal(
            ReadOnlyVolumeGuard.Verdict.Block,
            ReadOnlyVolumeGuard.Decide(@"D:\x.exe", false, Env("0"), _ => true));
        Assert.Equal(
            ReadOnlyVolumeGuard.Verdict.Block,
            ReadOnlyVolumeGuard.Decide(@"D:\x.exe", false, Env("true"), _ => true));
    }

    [Fact]
    public void Enforce_WritableVolume_StartsWithNoDialog()
    {
        var log = new List<string>();

        var exit = ReadOnlyVolumeGuard.Enforce(
            @"C:\a\x.exe", false, NoEnv, _ => false,
            askUser: () => throw new InvalidOperationException("no dialog"),
            directoryWritable: _ => true, log: log.Add);

        Assert.Null(exit);
        Assert.Empty(log);
    }

    [Fact]
    public void Enforce_ReadOnlyVolume_ShowsTheDialog_ExitsWithOne_AndOpensTheFolderOnOk()
    {
        var log = new List<string>();
        var opened = new List<string>();

        var exit = ReadOnlyVolumeGuard.Enforce(
            @"E:\a\x.exe", false, NoEnv, _ => true,
            askUser: () => true, openFolder: opened.Add, log: log.Add);

        Assert.Equal(1, exit);
        Assert.Equal(new[] { ReadOnlyVolumeGuard.ProgramsFolder() }, opened);
        Assert.Contains(log, l => l.Contains("refused to start from the read-only volume"));
    }

    [Fact]
    public void Enforce_ReadOnlyVolume_CancelOpensNothing()
    {
        var opened = new List<string>();

        var exit = ReadOnlyVolumeGuard.Enforce(
            @"E:\a\x.exe", false, NoEnv, _ => true,
            askUser: () => false, openFolder: opened.Add, log: _ => { });

        Assert.Equal(1, exit);
        Assert.Empty(opened);
    }

    [Fact]
    public void Enforce_Override_StartsAndLogs()
    {
        var log = new List<string>();

        var exit = ReadOnlyVolumeGuard.Enforce(
            @"E:\a\x.exe", false, n => n == ReadOnlyVolumeGuard.OverrideEnvVar ? "1" : null, _ => true,
            askUser: () => throw new InvalidOperationException("no dialog"), log: log.Add);

        Assert.Null(exit);
        Assert.Contains(log, l => l.Contains("SSG_ALLOW_READONLY_VOLUME=1"));
    }

    [Fact]
    public void Enforce_Packaged_NeverBlocks_AndNeverProbes()
    {
        var exit = ReadOnlyVolumeGuard.Enforce(
            @"C:\Program Files\WindowsApps\x\x.exe", true, NoEnv,
            isReadOnly: _ => throw new InvalidOperationException("must not probe"),
            directoryWritable: _ => throw new InvalidOperationException("must not probe"),
            log: _ => { });

        Assert.Null(exit);
    }

    [Fact]
    public void Enforce_WritableVolumeButFolderNotWritable_StartsAndLogsAWarning()
    {
        var log = new List<string>();

        var exit = ReadOnlyVolumeGuard.Enforce(
            @"C:\Program Files\SigmaShakeDesktop\x.exe", false, NoEnv, _ => false,
            directoryWritable: _ => false, log: log.Add);

        Assert.Null(exit);
        var line = Assert.Single(log);
        Assert.Contains("cannot be written", line);
    }

    [Fact]
    public void Enforce_NoProgramPath_StartsWithoutAFolderCheck()
    {
        var exit = ReadOnlyVolumeGuard.Enforce(
            "", false, NoEnv, _ => false,
            directoryWritable: _ => throw new InvalidOperationException("no folder"), log: _ => { });

        Assert.Null(exit);
    }

    [Fact]
    public void Enforce_DefaultSeams_RealVolumeOfTheTestHost_Starts()
    {
        lock (TestEnv.EnvGate)
        {
            var saved = Environment.GetEnvironmentVariable(ReadOnlyVolumeGuard.OverrideEnvVar);
            Environment.SetEnvironmentVariable(ReadOnlyVolumeGuard.OverrideEnvVar, null);
            try
            {
                var exit = ReadOnlyVolumeGuard.Enforce(Path.Combine(Path.GetTempPath(), "x.exe"), false, log: _ => { });

                Assert.Null(exit);
            }
            finally
            {
                Environment.SetEnvironmentVariable(ReadOnlyVolumeGuard.OverrideEnvVar, saved);
            }
        }
    }

    [Fact]
    public void IsOnReadOnlyVolume_WritableVolume_IsFalse()
    {
        Assert.False(ReadOnlyVolumeGuard.IsOnReadOnlyVolume(Path.GetTempPath()));
        Assert.False(ReadOnlyVolumeGuard.IsOnReadOnlyVolume(typeof(object).Assembly.Location));
    }

    [Fact]
    public void IsOnReadOnlyVolume_VolumeCannotBeRead_FailsOpen()
    {
        var free = Enumerable.Range('Q', 'Z' - 'Q' + 1)
            .Select(c => $"{(char)c}:\\")
            .FirstOrDefault(root => !Directory.Exists(root));
        if (free is null)
        {
            return;
        }

        Assert.False(ReadOnlyVolumeGuard.IsOnReadOnlyVolume(free + "x.exe"));
    }

    [Theory]
    [InlineData(@"C:\a\b.exe", "C:")]
    [InlineData(@"\\server\share\dir\x.exe", @"\\server\share")]
    public void VolumeRoot_NamesTheRootOfThePath(string path, string expected)
    {
        Assert.Equal(expected, ReadOnlyVolumeGuard.VolumeRoot(path)!.TrimEnd('\\'));
    }

    [Theory]
    [InlineData("")]
    [InlineData("bad\0path")]
    public void VolumeRoot_NoUsableRoot_IsNull(string path)
    {
        Assert.Null(ReadOnlyVolumeGuard.VolumeRoot(path));
        Assert.False(ReadOnlyVolumeGuard.IsOnReadOnlyVolume(path));
    }

    [Fact]
    public void IsDirectoryWritable_TempFolder_IsTrue_AndLeavesNoProbeFile()
    {
        var dir = TestEnv.NewTempDir("rov-write");
        try
        {
            Assert.True(ReadOnlyVolumeGuard.IsDirectoryWritable(dir));
            Assert.Empty(Directory.GetFileSystemEntries(dir));
        }
        finally
        {
            TestEnv.TryDeleteDir(dir);
        }
    }

    [Fact]
    public void IsDirectoryWritable_MissingFolder_IsFalse()
    {
        Assert.False(ReadOnlyVolumeGuard.IsDirectoryWritable(Path.Combine(Path.GetTempPath(), $"no-{Guid.NewGuid():N}")));
    }

    [Fact]
    public void ProgramsFolder_IsUnderLocalAppData()
    {
        Assert.EndsWith("Programs", ReadOnlyVolumeGuard.ProgramsFolder());
    }

    [Fact]
    public void Message_TellsTheUserWhatToDo_InAscii()
    {
        Assert.Contains("installer", ReadOnlyVolumeGuard.Message);
        Assert.Contains("eject", ReadOnlyVolumeGuard.Message);
        Assert.All(ReadOnlyVolumeGuard.Message + ReadOnlyVolumeGuard.Title, c => Assert.True(c < 128));
    }
}

public sealed class PathRegistrationTests
{
    private const string Dir = @"C:\Users\u\AppData\Local\Programs\SigmaShakeDesktop\binaries";

    private sealed class Harness : IDisposable
    {
        private readonly string _rel = $@"Software\SigmaShakeDesktopTests\{Guid.NewGuid():N}";
        private readonly RegistryKey _root;
        private readonly TempHomeScope _home;
        public readonly HashSet<string> Existing = new(StringComparer.OrdinalIgnoreCase);
        public readonly HashSet<string> Dirs = new(StringComparer.OrdinalIgnoreCase);
        public string? ProcessPath = @"C:\Windows\System32";
        public int Broadcasts;

        public Harness(string? userPath, RegistryValueKind kind = RegistryValueKind.ExpandString)
        {
            _home = new TempHomeScope("pathreg");
            _root = Registry.CurrentUser.CreateSubKey(_rel, writable: true)!;
            RegistryHive.CurrentUser = () => _root;
            if (userPath is not null)
            {
                using var env = _root.CreateSubKey("Environment", writable: true)!;
                env.SetValue("Path", userPath, kind);
            }

            Existing.Add(Path.Combine(Dir, "ssg.exe"));
            Dirs.Add(Dir);
        }

        public PathRegistration.Env Env(bool packaged = false, string windowsApps = @"C:\Users\u\AppData\Local\Microsoft\WindowsApps") => new(
            Dir,
            packaged,
            name => name == "PATH" ? ProcessPath : name == "USERPROFILE" ? @"C:\Users\u" : null,
            Existing.Contains,
            Dirs.Contains,
            () => Broadcasts++,
            _home.Path("path-registration.json"),
            windowsApps);

        public string? UserPath()
        {
            using var env = _root.OpenSubKey("Environment");
            return env?.GetValue("Path", null, RegistryValueOptions.DoNotExpandEnvironmentNames) as string;
        }

        public void SetUserPath(string value)
        {
            using var env = _root.CreateSubKey("Environment", writable: true)!;
            env.SetValue("Path", value, RegistryValueKind.ExpandString);
        }

        public RegistryValueKind UserPathKind()
        {
            using var env = _root.OpenSubKey("Environment")!;
            return env.GetValueKind("Path");
        }

        public string ConsentFile => _home.Path("path-registration.json");

        public void Dispose()
        {
            RegistryHive.CurrentUser = () => Registry.CurrentUser;
            _root.Dispose();
            try { Registry.CurrentUser.DeleteSubKeyTree(_rel, throwOnMissingSubKey: false); } catch { }
            _home.Dispose();
        }
    }

    [Theory]
    [InlineData(@"C:\a\b", @"c:\A\B\", true)]
    [InlineData(@"C:\a\b", "\"C:\\a\\b\"", true)]
    [InlineData(@"C:\a\b", @"C:\a\c", false)]
    [InlineData(@"%USERPROFILE%\bin", @"C:\Users\u\bin", true)]
    public void SameEntry_IgnoresCaseQuotesSlashAndVariables(string a, string b, bool expected)
    {
        Func<string, string?> env = n => n == "USERPROFILE" ? @"C:\Users\u" : null;

        Assert.Equal(expected, PathRegistration.SameEntry(a, b, env));
    }

    [Fact]
    public void Normalize_KeepsAnUnknownVariable()
    {
        Assert.Equal(@"%NO_SUCH_VAR_XYZ%\bin", PathRegistration.Normalize(@"%NO_SUCH_VAR_XYZ%\bin\", _ => null));
    }

    [Fact]
    public void Split_DropsEmptyParts()
    {
        Assert.Equal(new[] { "a", "b" }, PathRegistration.Split("a;;b; ;"));
        Assert.Empty(PathRegistration.Split(null));
    }

    [Theory]
    [InlineData(@"C:\x\SigmaShakeDesktop\binaries", true)]
    [InlineData(@"C:\x\sigmashakedesktop\BINARIES\", true)]
    [InlineData(@"C:\x\Other\binaries", false)]
    [InlineData(@"C:\x\SigmaShakeDesktop", false)]
    [InlineData(@"binaries", false)]
    public void LooksLikeProductBinaries_NeedsBothFolderNames(string entry, bool expected)
    {
        Assert.Equal(expected, PathRegistration.LooksLikeProductBinaries(entry));
    }

    [Fact]
    public void NextPath_AddsTheFolder_AndIsIdempotent()
    {
        var first = PathRegistration.NextPath(@"C:\a;C:\b", Dir, _ => true);
        var second = PathRegistration.NextPath(first, Dir, _ => true);

        Assert.Equal(@"C:\a;C:\b;" + Dir, first);
        Assert.Equal(first, second);
        Assert.Equal(Dir, PathRegistration.NextPath(null, Dir, _ => true));
    }

    [Fact]
    public void NextPath_RemovesOnlyStaleEntriesOfTheProduct()
    {
        var stale = @"D:\old\SigmaShakeDesktop\binaries";
        var liveOld = @"E:\live\SigmaShakeDesktop\binaries";
        var path = $@"C:\a;{stale};{liveOld};C:\x\Other\binaries";

        var next = PathRegistration.NextPath(path, Dir, d => d != stale);

        Assert.Equal($@"C:\a;{liveOld};C:\x\Other\binaries;{Dir}", next);
    }

    [Fact]
    public void NextPath_KeepsTheCurrentEntry_EvenWhenTheFolderIsMissing()
    {
        var path = $@"C:\a;{Dir}";

        Assert.Equal(path, PathRegistration.NextPath(path, Dir, _ => false));
    }

    [Fact]
    public void WithoutEntry_RemovesOnlyThatFolder()
    {
        Assert.Equal(@"C:\a;C:\b", PathRegistration.WithoutEntry($@"C:\a;{Dir};C:\b", Dir));
    }

    [Fact]
    public void ForeignSsgBefore_FindsTheFirstOtherSsg_AndStopsAtOurFolder()
    {
        var files = new HashSet<string>(StringComparer.OrdinalIgnoreCase) { @"C:\t\ssg.exe", @"C:\u\ssg.exe" };

        Assert.Equal(@"C:\t\ssg.exe", PathRegistration.ForeignSsgBefore(@"C:\w;C:\t;C:\u", Dir, files.Contains));
        Assert.Null(PathRegistration.ForeignSsgBefore($@"C:\w;{Dir};C:\t", Dir, files.Contains));
        Assert.Null(PathRegistration.ForeignSsgBefore(@"C:\w", Dir, files.Contains));
        Assert.Null(PathRegistration.ForeignSsgBefore(null, Dir, files.Contains));
    }

    [Fact]
    public void Ensure_ExplicitRequest_AddsTheFolder_KeepsTheValueKind_Broadcasts_AndRecordsConsent()
    {
        lock (TestEnv.EnvGate)
        {
            using var h = new Harness(@"%USERPROFILE%\bin;C:\a");

            var result = PathRegistration.Ensure(h.Env(), explicitRequest: true);

            Assert.Equal(PathRegistration.Status.Registered, result.Status);
            Assert.True(result.Changed);
            Assert.Equal($@"%USERPROFILE%\bin;C:\a;{Dir}", h.UserPath());
            Assert.Equal(RegistryValueKind.ExpandString, h.UserPathKind());
            Assert.Equal(1, h.Broadcasts);
            Assert.Contains("\"enabled\":true", File.ReadAllText(h.ConsentFile));
        }
    }

    [Fact]
    public void Ensure_SecondRun_ChangesNothing_AndDoesNotBroadcastAgain()
    {
        lock (TestEnv.EnvGate)
        {
            using var h = new Harness(@"C:\a");
            PathRegistration.Ensure(h.Env(), explicitRequest: true);
            var before = h.UserPath();

            var again = PathRegistration.Ensure(h.Env());

            Assert.Equal(PathRegistration.Status.AlreadyRegistered, again.Status);
            Assert.False(again.Changed);
            Assert.Equal(before, h.UserPath());
            Assert.Equal(1, h.Broadcasts);
        }
    }

    [Fact]
    public void Ensure_NoUserPathValue_CreatesIt()
    {
        lock (TestEnv.EnvGate)
        {
            using var h = new Harness(userPath: null);

            var result = PathRegistration.Ensure(h.Env(), explicitRequest: true);

            Assert.Equal(PathRegistration.Status.Registered, result.Status);
            Assert.Equal(Dir, h.UserPath());
        }
    }

    [Fact]
    public void Ensure_StringKind_IsKeptAsString()
    {
        lock (TestEnv.EnvGate)
        {
            using var h = new Harness(@"C:\a", RegistryValueKind.String);

            PathRegistration.Ensure(h.Env(), explicitRequest: true);

            Assert.Equal(RegistryValueKind.String, h.UserPathKind());
        }
    }

    [Fact]
    public void Ensure_NoConsent_AndNoEntry_DoesNothing()
    {
        lock (TestEnv.EnvGate)
        {
            using var h = new Harness(@"C:\a");

            var result = PathRegistration.Ensure(h.Env());

            Assert.Equal(PathRegistration.Status.NoConsent, result.Status);
            Assert.Equal(@"C:\a", h.UserPath());
            Assert.Equal(0, h.Broadcasts);
            Assert.False(File.Exists(h.ConsentFile));
        }
    }

    [Fact]
    public void Ensure_EntryOfTheInstaller_IsAConsent_AndIsRecorded()
    {
        lock (TestEnv.EnvGate)
        {
            using var h = new Harness($@"C:\a;{Dir}");

            var result = PathRegistration.Ensure(h.Env());

            Assert.Equal(PathRegistration.Status.AlreadyRegistered, result.Status);
            Assert.False(result.Changed);
            Assert.Contains("\"enabled\":true", File.ReadAllText(h.ConsentFile));
        }
    }

    [Fact]
    public void Ensure_Repair_ReAddsAnEntryThatWasRemoved_AfterConsent()
    {
        lock (TestEnv.EnvGate)
        {
            using var h = new Harness($@"C:\a;{Dir}");
            PathRegistration.Ensure(h.Env());
            h.SetUserPath(@"C:\a");

            var result = PathRegistration.Ensure(h.Env());

            Assert.Equal(PathRegistration.Status.Registered, result.Status);
            Assert.EndsWith(Dir, h.UserPath());
        }
    }

    [Fact]
    public void Ensure_Repair_ReplacesAStaleEntryOfAMovedInstall()
    {
        lock (TestEnv.EnvGate)
        {
            var stale = @"D:\old\SigmaShakeDesktop\binaries";
            using var h = new Harness($@"C:\a;{stale}");

            var result = PathRegistration.Ensure(h.Env(), explicitRequest: true);

            Assert.True(result.Changed);
            Assert.Equal($@"C:\a;{Dir}", h.UserPath());
        }
    }

    [Fact]
    public void Ensure_OptedOut_IsRespected_UntilTheUserAsksAgain()
    {
        lock (TestEnv.EnvGate)
        {
            using var h = new Harness($@"C:\a;{Dir}");
            var removed = PathRegistration.Unregister(h.Env());

            var startup = PathRegistration.Ensure(h.Env());
            var explicitAgain = PathRegistration.Ensure(h.Env(), explicitRequest: true);

            Assert.Equal(PathRegistration.Status.Unregistered, removed.Status);
            Assert.True(removed.Changed);
            Assert.Equal(PathRegistration.Status.OptedOut, startup.Status);
            Assert.Equal(PathRegistration.Status.Registered, explicitAgain.Status);
            Assert.Contains("\"enabled\":true", File.ReadAllText(h.ConsentFile));
        }
    }

    [Fact]
    public void Ensure_NoBundledSsg_DoesNothing()
    {
        lock (TestEnv.EnvGate)
        {
            using var h = new Harness(@"C:\a");
            h.Existing.Clear();

            var result = PathRegistration.Ensure(h.Env(), explicitRequest: true);

            Assert.Equal(PathRegistration.Status.NoBundledSsg, result.Status);
            Assert.Equal(@"C:\a", h.UserPath());
        }
    }

    [Fact]
    public void Ensure_ForeignSsgOnThePath_IsNotHidden()
    {
        lock (TestEnv.EnvGate)
        {
            using var h = new Harness(@"C:\a");
            h.ProcessPath = @"C:\Windows;C:\Tools";
            h.Existing.Add(@"C:\Tools\ssg.exe");

            var result = PathRegistration.Ensure(h.Env(), explicitRequest: true);

            Assert.Equal(PathRegistration.Status.ForeignSsg, result.Status);
            Assert.Contains(@"C:\Tools\ssg.exe", result.Detail);
            Assert.Equal(@"C:\a", h.UserPath());
            Assert.Equal(0, h.Broadcasts);
        }
    }

    [Fact]
    public void Ensure_RegistryFailure_IsReported_NotRaised()
    {
        lock (TestEnv.EnvGate)
        {
            using var h = new Harness(@"C:\a");
            RegistryHive.CurrentUser = () => throw new UnauthorizedAccessException("denied");

            var result = PathRegistration.Ensure(h.Env(), explicitRequest: true);
            var removed = PathRegistration.Unregister(h.Env());
            var status = PathRegistration.GetStatus(h.Env());

            Assert.Equal(PathRegistration.Status.Failed, result.Status);
            Assert.Equal(PathRegistration.Status.Failed, removed.Status);
            Assert.Equal(PathRegistration.Status.Failed, status.Status);
        }
    }

    [Fact]
    public void Ensure_UnreadableConsentFile_IsTreatedAsNoConsent()
    {
        lock (TestEnv.EnvGate)
        {
            using var h = new Harness(@"C:\a");
            File.WriteAllText(h.ConsentFile, "{ not json");

            Assert.Equal(PathRegistration.Status.NoConsent, PathRegistration.Ensure(h.Env()).Status);

            File.WriteAllText(h.ConsentFile, "{\"enabled\":\"yes\"}");
            Assert.Equal(PathRegistration.Status.NoConsent, PathRegistration.Ensure(h.Env()).Status);
        }
    }

    [Fact]
    public void Ensure_ConsentFileCannotBeWritten_StillRegisters()
    {
        lock (TestEnv.EnvGate)
        {
            using var h = new Harness(@"C:\a");
            Directory.CreateDirectory(h.ConsentFile);

            var result = PathRegistration.Ensure(h.Env(), explicitRequest: true);

            Assert.Equal(PathRegistration.Status.Registered, result.Status);
        }
    }

    [Fact]
    public void Package_AliasPresent_OnThePath_IsReported_AndNothingIsWritten()
    {
        lock (TestEnv.EnvGate)
        {
            const string apps = @"C:\Users\u\AppData\Local\Microsoft\WindowsApps";
            using var h = new Harness(@"C:\a");
            h.Existing.Add(Path.Combine(apps, "ssg.exe"));
            h.ProcessPath = $@"C:\Windows;{apps}";

            var result = PathRegistration.Ensure(h.Env(packaged: true), explicitRequest: true);
            var removed = PathRegistration.Unregister(h.Env(packaged: true));
            var status = PathRegistration.GetStatus(h.Env(packaged: true));

            Assert.All(new[] { result, removed, status }, r => Assert.Equal(PathRegistration.Status.PackageAliasPresent, r.Status));
            Assert.Contains("its folder is on the PATH", result.Detail);
            Assert.Equal(@"C:\a", h.UserPath());
            Assert.Equal(0, h.Broadcasts);
            Assert.False(File.Exists(h.ConsentFile));
        }
    }

    [Fact]
    public void Package_AliasPresent_FolderNotOnThePath_SaysSo()
    {
        lock (TestEnv.EnvGate)
        {
            const string apps = @"C:\Users\u\AppData\Local\Microsoft\WindowsApps";
            using var h = new Harness(@"C:\a");
            h.Existing.Add(Path.Combine(apps, "ssg.exe"));

            var result = PathRegistration.GetStatus(h.Env(packaged: true));

            Assert.Equal(PathRegistration.Status.PackageAliasPresent, result.Status);
            Assert.Contains("not on the PATH", result.Detail);
        }
    }

    [Fact]
    public void Package_AliasMissing_IsReported()
    {
        lock (TestEnv.EnvGate)
        {
            using var h = new Harness(@"C:\a");

            var result = PathRegistration.Ensure(h.Env(packaged: true));

            Assert.Equal(PathRegistration.Status.PackageAliasMissing, result.Status);
        }
    }

    [Fact]
    public void GetStatus_ReportsWithoutChange()
    {
        lock (TestEnv.EnvGate)
        {
            using var h = new Harness($@"C:\a;{Dir}");
            var present = PathRegistration.GetStatus(h.Env());
            using var h2 = new Harness(@"C:\a");
            var absent = PathRegistration.GetStatus(h2.Env());

            Assert.Equal(PathRegistration.Status.AlreadyRegistered, present.Status);
            Assert.Equal(PathRegistration.Status.NotRegistered, absent.Status);
            Assert.Equal(0, h.Broadcasts + h2.Broadcasts);
        }
    }

    [Fact]
    public void Unregister_EntryNotThere_SaysSo()
    {
        lock (TestEnv.EnvGate)
        {
            using var h = new Harness(@"C:\a");

            var result = PathRegistration.Unregister(h.Env());

            Assert.False(result.Changed);
            Assert.Equal("the entry was not there", result.Detail);
            Assert.Equal(@"C:\a", h.UserPath());
        }
    }

    [Fact]
    public void RunFlag_NoFlag_ReturnsNull()
    {
        Assert.Null(PathRegistration.RunFlag(new[] { "--version" }, new StringWriter()));
        Assert.Null(PathRegistration.RunFlag(Array.Empty<string>(), new StringWriter()));
    }

    [Fact]
    public void RunFlag_RegisterStatusUnregister_PrintJson_AndSetTheExitCode()
    {
        lock (TestEnv.EnvGate)
        {
            using var h = new Harness(@"C:\a");
            JsonElement Run(string flag, out int code)
            {
                var output = new StringWriter();
                code = PathRegistration.RunFlag(new[] { flag }, output, h.Env())!.Value;
                return JsonDocument.Parse(output.ToString()).RootElement.Clone();
            }

            var register = Run("--REGISTER-PATH", out var registerCode);
            var status = Run(PathRegistration.StatusFlag, out var statusCode);
            var unregister = Run(PathRegistration.UnregisterFlag, out var unregisterCode);

            Assert.Equal(new[] { 0, 0, 0 }, new[] { registerCode, statusCode, unregisterCode });
            Assert.Equal("Registered", register.GetProperty("status").GetString());
            Assert.Equal("register-path", register.GetProperty("command").GetString());
            Assert.Equal("AlreadyRegistered", status.GetProperty("status").GetString());
            Assert.Equal("Unregistered", unregister.GetProperty("status").GetString());
        }
    }

    [Fact]
    public void RunFlag_Failure_ExitsWithOne()
    {
        lock (TestEnv.EnvGate)
        {
            using var h = new Harness(@"C:\a");
            h.Existing.Clear();

            Assert.Equal(1, PathRegistration.RunFlag(new[] { PathRegistration.RegisterFlag }, new StringWriter(), h.Env()));
        }
    }

    [Fact]
    public void Defaults_PointAtTheBundleAndTheHome()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("pathreg-defaults");

            var env = PathRegistration.Defaults();

            Assert.EndsWith("binaries", env.BinariesDir);
            Assert.Equal(Path.Combine(home.HomeDir, "path-registration.json"), env.StatePath);
            Assert.False(env.Packaged);
        }
    }

    [Fact]
    public void ProgramFlag_PathStatus_IsHeadless()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("pathreg-program");
            var saved = Console.Out;
            var output = new StringWriter();
            Console.SetOut(output);
            try
            {
                var handled = Program.TryHandleHeadless(new[] { PathRegistration.StatusFlag }, out var code);

                Assert.True(handled);
                Assert.Equal(0, code);
                Assert.Contains("\"command\": \"path-status\"", output.ToString());
            }
            finally
            {
                Console.SetOut(saved);
            }
        }
    }
}

public sealed class GovernedFoldersTests
{
    private sealed class FakeList : IFolderAccessList
    {
        public readonly Dictionary<string, string> Items = new();
        public bool ThrowOnAdd;
        public bool ThrowOnResolve;

        public void AddOrReplace(string token, string path)
        {
            if (ThrowOnAdd) throw new UnauthorizedAccessException("denied");
            Items[token] = path;
        }

        public string? Resolve(string token)
        {
            if (ThrowOnResolve) throw new InvalidOperationException("broken");
            return Items.TryGetValue(token, out var p) ? p : null;
        }
    }

    private static void With(bool packaged, FakeList list, Action<string> body)
    {
        using (TestEnv.EnterGate())
        {
            using var home = new TempHomeScope("governed");
            var savedPackaged = GovernedFolders.Packaged;
            var savedList = GovernedFolders.AccessList;
            GovernedFolders.Packaged = () => packaged;
            GovernedFolders.AccessList = () => list;
            try
            {
                body(home.HomeDir);
            }
            finally
            {
                GovernedFolders.Packaged = savedPackaged;
                GovernedFolders.AccessList = savedList;
            }
        }
    }

    private static string NewFolder(string home, string name)
    {
        var dir = Path.Combine(home, name);
        Directory.CreateDirectory(dir);
        return dir;
    }

    [Fact]
    public void TokenFor_IsStable_AndIgnoresCaseAndTrailingSlash()
    {
        var a = GovernedFolders.TokenFor(@"C:\Work\Proj");
        Assert.Equal(a, GovernedFolders.TokenFor(@"c:\work\proj\"));
        Assert.NotEqual(a, GovernedFolders.TokenFor(@"C:\Work\Other"));
        Assert.StartsWith("ssg-folder-", a);
        Assert.Equal("ssg-folder-".Length + 16, a.Length);
    }

    [Fact]
    public void Direct_Store_ChecksTheFolder_AndTouchesNoAccessList()
    {
        With(false, new FakeList { ThrowOnAdd = true }, home =>
        {
            Assert.True(GovernedFolders.Store(NewFolder(home, "p")));
            Assert.False(GovernedFolders.Store(Path.Combine(home, "missing")));
            Assert.False(GovernedFolders.Store(""));
            Assert.False(GovernedFolders.Store("  "));
        });
    }

    [Fact]
    public void Direct_RecordPrimary_RoundTrips_ThroughTheStateFile()
    {
        With(false, new FakeList(), home =>
        {
            var dir = NewFolder(home, "proj");

            Assert.True(GovernedFolders.RecordPrimary(dir));

            Assert.Equal(Path.GetFullPath(dir), GovernedFolders.PrimaryGovernedPath());
            Assert.Contains("\"primary\"", File.ReadAllText(GovernedFolders.StatePath()));
            Assert.False(File.Exists(GovernedFolders.StatePath() + ".tmp"));
        });
    }

    [Fact]
    public void Direct_PrimaryFolderThatWasDeleted_IsNull()
    {
        With(false, new FakeList(), home =>
        {
            var dir = NewFolder(home, "gone");
            GovernedFolders.RecordPrimary(dir);
            Directory.Delete(dir);

            Assert.Null(GovernedFolders.PrimaryGovernedPath());
        });
    }

    [Fact]
    public void RecordPrimary_Blank_IsIgnored_AndNoStateMeansNoPrimary()
    {
        With(false, new FakeList(), _ =>
        {
            Assert.False(GovernedFolders.RecordPrimary(""));
            Assert.Null(GovernedFolders.PrimaryGovernedPath());
        });
    }

    [Theory]
    [InlineData("{ not json")]
    [InlineData("{}")]
    [InlineData("{\"primary\":null}")]
    [InlineData("{\"primary\":\"\"}")]
    public void PrimaryGovernedPath_BadState_IsNull(string text)
    {
        With(false, new FakeList(), home =>
        {
            File.WriteAllText(GovernedFolders.StatePath(), text);

            Assert.Null(GovernedFolders.PrimaryGovernedPath());
        });
    }

    [Fact]
    public void RecordPrimary_StateFileIsADirectory_ReturnsFalse()
    {
        With(false, new FakeList(), home =>
        {
            Directory.CreateDirectory(GovernedFolders.StatePath());

            Assert.False(GovernedFolders.RecordPrimary(NewFolder(home, "p")));
        });
    }

    [Fact]
    public void Direct_BeginAccess_ReturnsThePath_OnlyForAnExistingFolder()
    {
        With(false, new FakeList(), home =>
        {
            var dir = NewFolder(home, "x");

            Assert.Equal(Path.GetFullPath(dir), GovernedFolders.BeginAccess(dir));
            Assert.Null(GovernedFolders.BeginAccess(Path.Combine(home, "nope")));
            Assert.Null(GovernedFolders.BeginAccess(""));
        });
    }

    [Fact]
    public void Package_Store_AddsAnEntryToTheFutureAccessList()
    {
        var list = new FakeList();
        With(true, list, home =>
        {
            var dir = NewFolder(home, "granted");

            Assert.True(GovernedFolders.Store(dir));

            var entry = Assert.Single(list.Items);
            Assert.Equal(GovernedFolders.TokenFor(dir), entry.Key);
            Assert.Equal(Path.GetFullPath(dir), entry.Value);
        });
    }

    [Fact]
    public void Package_Store_GrantFails_ReturnsFalse_WithoutThrowing()
    {
        With(true, new FakeList { ThrowOnAdd = true }, home =>
        {
            Assert.False(GovernedFolders.Store(NewFolder(home, "g")));
        });
    }

    [Fact]
    public void Package_PrimaryNeedsALiveGrant()
    {
        var list = new FakeList();
        With(true, list, home =>
        {
            var granted = NewFolder(home, "granted");
            var ungranted = NewFolder(home, "ungranted");
            GovernedFolders.Store(granted);

            GovernedFolders.RecordPrimary(ungranted);
            Assert.Null(GovernedFolders.PrimaryGovernedPath());

            GovernedFolders.RecordPrimary(granted);
            Assert.Equal(Path.GetFullPath(granted), GovernedFolders.PrimaryGovernedPath());

            list.Items.Clear();
            Assert.Null(GovernedFolders.PrimaryGovernedPath());
        });
    }

    [Fact]
    public void Package_BeginAccess_ResolvesTheGrant_AndFailsClosedWhenTheListBreaks()
    {
        var list = new FakeList();
        With(true, list, home =>
        {
            var dir = NewFolder(home, "g");
            GovernedFolders.Store(dir);

            Assert.Equal(Path.GetFullPath(dir), GovernedFolders.BeginAccess(dir));

            list.ThrowOnResolve = true;
            Assert.Null(GovernedFolders.BeginAccess(dir));
        });
    }

    [Fact]
    public void Package_RealWinRtAdapter_FailsWithoutPackageIdentity_AndDoesNotCrash()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("governed-winrt");
            var savedPackaged = GovernedFolders.Packaged;
            var savedList = GovernedFolders.AccessList;
            GovernedFolders.Packaged = () => true;
            GovernedFolders.AccessList = () => new WinRtFolderAccessList();
            try
            {
                var dir = NewFolder(home.HomeDir, "w");

                Assert.False(GovernedFolders.Store(dir));
                Assert.Null(GovernedFolders.BeginAccess(dir));
            }
            finally
            {
                GovernedFolders.Packaged = savedPackaged;
                GovernedFolders.AccessList = savedList;
            }
        }
    }

    [Theory]
    [InlineData(null, @"C:\Users\u", "Folder: ~ (default)")]
    [InlineData("", @"C:\Users\u", "Folder: ~ (default)")]
    [InlineData(@"C:\Users\u", @"C:\Users\u", "Folder: ~")]
    [InlineData(@"c:\users\U\", @"C:\Users\u", "Folder: ~")]
    [InlineData(@"C:\Users\u\Work\p", @"C:\Users\u", @"Folder: ~\Work\p")]
    [InlineData(@"D:\Work\p", @"C:\Users\u", @"Folder: D:\Work\p")]
    [InlineData(@"C:\Users\" + "u2" + @"\p", @"C:\Users\u", @"Folder: C:\Users\" + "u2" + @"\p")]
    [InlineData(@"D:\p", "", @"Folder: D:\p")]
    public void FolderLabel_ShortensTheHomeFolder(string? path, string home, string expected)
    {
        Assert.Equal(expected, GovernedFolders.FolderLabel(path, home));
    }

    [Fact]
    public void TrayRow_ChangeGovernedFolder_ShowsInTheStoreLaneOnly()
    {
        var store = Menus.BuildTrayMenu(new TrayMenuState("1.0.0", null, null, StoreLane: true)).OfType<TrayButton>().ToList();
        var direct = Menus.BuildTrayMenu(new TrayMenuState("1.0.0", null, null, StoreLane: false)).OfType<TrayButton>().ToList();

        var row = Assert.Single(store, b => b.Action == "change-governed-folder");
        Assert.Equal("Change Governed Folder...", row.Label);
        Assert.DoesNotContain(direct, b => b.Action == "change-governed-folder");
        Assert.Contains("change-governed-folder", Menus.KnownActions);
    }
}

public sealed class PendingNavigationHandOffTests
{
    [Fact]
    public void ResolveDashboardPath_NamedPathWins_AndLeavesTheQueue()
    {
        var queue = new PendingNavigation();
        queue.Queue(PendingNavigation.DashboardRoot);

        Assert.Equal("/plugins", queue.ResolveDashboardPath("/plugins"));
        Assert.Equal("/", queue.Take());
    }

    [Fact]
    public void ResolveDashboardPath_NoPath_TakesTheQueuedLinkOnce()
    {
        var queue = new PendingNavigation();
        queue.Queue(PendingNavigation.DashboardRoot);

        Assert.Equal("/", queue.ResolveDashboardPath(""));
        Assert.Equal("", queue.ResolveDashboardPath(""));
    }

    [Fact]
    public void ResolveDashboardPath_NothingQueued_IsTheDefaultPage()
    {
        Assert.Equal("", new PendingNavigation().ResolveDashboardPath(""));
    }

    [Fact]
    public void ResolveDashboardPath_AFullUrlInTheQueue_IsDropped()
    {
        var queue = new PendingNavigation();
        queue.Queue("http://127.0.0.1:5599/x");

        Assert.Equal("", queue.ResolveDashboardPath(""));
        Assert.Equal("", queue.Take());
    }

    [Fact]
    public void DeepLinkDuringSetup_IsQueuedThenHandedToTheFirstDashboardOpen()
    {
        var intents = ArgvRouter.Classify(new[] { "sigmashake://open" });
        var queue = new PendingNavigation();
        var setupActive = true;

        foreach (var intent in intents)
        {
            Assert.Equal(ArgIntentKind.RaiseDashboard, intent.Kind);
            if (setupActive)
            {
                Assert.True(queue.Queue(PendingNavigation.DashboardRoot));
            }
        }

        var firstOpen = queue.ResolveDashboardPath("");
        var laterOpen = queue.ResolveDashboardPath("");

        Assert.Equal("/", firstOpen);
        Assert.Equal("", laterOpen);
    }

    [Fact]
    public void ALaterLink_ReplacesAnEarlierOne_InTheSingleSlot()
    {
        var queue = new PendingNavigation();
        queue.Queue("/a");
        queue.Queue("/b");

        Assert.Equal("/b", queue.ResolveDashboardPath(""));
    }
}
