using System;
using System.IO;
using System.Text.Json;
using System.Threading;
using SigmaShake.Desktop.Integration;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class WindowStateTests
{
    private const int FlushDeadlineMs = 5000;
    private const int PollStepMs = 25;

    private static bool WaitUntil(Func<bool> predicate)
    {
        var deadline = DateTime.UtcNow.AddMilliseconds(FlushDeadlineMs);
        while (DateTime.UtcNow < deadline)
        {
            if (predicate())
                return true;
            Thread.Sleep(PollStepMs);
        }
        return predicate();
    }

    private static void SaveAndAwait(string id, WindowFrame frame)
    {
        WindowState.SaveWindowFrame(id, frame);
        bool landed = WaitUntil(() => WindowState.LoadWindowFrame(id) is not null);
        Assert.True(landed, $"SaveWindowFrame('{id}') never flushed within {FlushDeadlineMs}ms");
    }

    [Fact]
    public void WindowFrame_ExposesPositionalProperties()
    {
        var f = new WindowFrame(10, 20, 800, 600);
        Assert.Equal(10, f.X);
        Assert.Equal(20, f.Y);
        Assert.Equal(800, f.Width);
        Assert.Equal(600, f.Height);
    }

    [Fact]
    public void WindowFrame_ValueEquality_AndDeconstruction()
    {
        var a = new WindowFrame(1, 2, 300, 400);
        var b = new WindowFrame(1, 2, 300, 400);
        var c = new WindowFrame(1, 2, 300, 401);

        Assert.Equal(a, b);
        Assert.True(a == b);
        Assert.NotEqual(a, c);
        Assert.True(a != c);
        Assert.Equal(a.GetHashCode(), b.GetHashCode());

        var (x, y, w, h) = a;
        Assert.Equal(1, x);
        Assert.Equal(2, y);
        Assert.Equal(300, w);
        Assert.Equal(400, h);
    }

    [Fact]
    public void LoadWindowFrame_NoFile_ReturnsNull()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ws-load-nofile");
            Assert.Null(WindowState.LoadWindowFrame("workspace"));
        }
    }

    [Fact]
    public void LoadWindowFrame_UnknownId_ReturnsNull()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ws-load-unknown");

            SaveAndAwait("workspace", new WindowFrame(0, 0, 1000, 700));

            Assert.Null(WindowState.LoadWindowFrame("dashboard"));
        }
    }

    [Fact]
    public void SaveWindowFrame_ThenLoad_RoundTrips()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ws-roundtrip");

            var frame = new WindowFrame(120, 240, 1280, 800);
            SaveAndAwait("workspace", frame);

            var loaded = WindowState.LoadWindowFrame("workspace");
            Assert.NotNull(loaded);
            Assert.Equal(frame, loaded);
        }
    }

    [Fact]
    public void SaveWindowFrame_DistinctIds_CoexistInSameFile()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ws-multi-id");

            var ws = new WindowFrame(0, 0, 1200, 800);
            var dash = new WindowFrame(50, 60, 900, 700);

            SaveAndAwait("workspace", ws);
            SaveAndAwait("dashboard", dash);

            Assert.Equal(ws, WindowState.LoadWindowFrame("workspace"));
            Assert.Equal(dash, WindowState.LoadWindowFrame("dashboard"));
        }
    }

    [Fact]
    public void SaveWindowFrame_SameId_LastWriteWins()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ws-overwrite");

            SaveAndAwait("workspace", new WindowFrame(0, 0, 800, 600));

            var updated = new WindowFrame(300, 150, 1024, 768);
            WindowState.SaveWindowFrame("workspace", updated);
            bool landed = WaitUntil(() => updated.Equals(WindowState.LoadWindowFrame("workspace")));
            Assert.True(landed, "second save never overwrote the first on disk");

            Assert.Equal(updated, WindowState.LoadWindowFrame("workspace"));
        }
    }

    [Fact]
    public void SaveWindowFrame_TooNarrow_IsRejected_NoFileWritten()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ws-narrow");

            WindowState.SaveWindowFrame("workspace", new WindowFrame(0, 0, 199, 600));

            bool wrote = WaitUntil(() => File.Exists(home.Path("desktop-window-state.json")));
            Assert.False(wrote);
            Assert.Null(WindowState.LoadWindowFrame("workspace"));
        }
    }

    [Fact]
    public void SaveWindowFrame_TooShort_IsRejected_NoFileWritten()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ws-short");

            WindowState.SaveWindowFrame("workspace", new WindowFrame(0, 0, 800, 149));

            bool wrote = WaitUntil(() => File.Exists(home.Path("desktop-window-state.json")));
            Assert.False(wrote);
            Assert.Null(WindowState.LoadWindowFrame("workspace"));
        }
    }

    [Theory]
    [InlineData(200, 150)]
    [InlineData(200, 600)]
    [InlineData(800, 150)]
    public void SaveWindowFrame_AtOrAboveMinSize_IsAccepted(int width, int height)
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope($"ws-min-{width}x{height}");

            var frame = new WindowFrame(5, 5, width, height);
            SaveAndAwait("workspace", frame);

            Assert.Equal(frame, WindowState.LoadWindowFrame("workspace"));
        }
    }

    [Fact]
    public void LoadWindowFrame_StoredTooSmall_IsFilteredToNull()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ws-stored-small");

            var json = """
            {
              "version": 1,
              "windows": {
                "workspace": { "x": 0, "y": 0, "width": 100, "height": 80 }
              }
            }
            """;
            File.WriteAllText(home.Path("desktop-window-state.json"), json);

            Assert.Null(WindowState.LoadWindowFrame("workspace"));
        }
    }

    [Fact]
    public void LoadWindowFrame_StoredValid_HandWrittenJson_IsReturned()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ws-stored-valid");

            var json = """
            {
              "version": 1,
              "windows": {
                "dashboard": { "x": 11, "y": 22, "width": 640, "height": 480 }
              }
            }
            """;
            File.WriteAllText(home.Path("desktop-window-state.json"), json);

            var loaded = WindowState.LoadWindowFrame("dashboard");
            Assert.NotNull(loaded);
            Assert.Equal(new WindowFrame(11, 22, 640, 480), loaded);
        }
    }

    [Fact]
    public void LoadWindowFrame_WrongVersion_IsIgnored()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ws-badversion");

            var json = """
            {
              "version": 2,
              "windows": {
                "workspace": { "x": 0, "y": 0, "width": 1000, "height": 700 }
              }
            }
            """;
            File.WriteAllText(home.Path("desktop-window-state.json"), json);

            Assert.Null(WindowState.LoadWindowFrame("workspace"));
        }
    }

    [Fact]
    public void LoadWindowFrame_MalformedJson_DegradesToNull()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ws-malformed");
            File.WriteAllText(home.Path("desktop-window-state.json"), "{ not valid json ");

            Assert.Null(WindowState.LoadWindowFrame("workspace"));
        }
    }

    [Fact]
    public void LoadWindowFrame_EmptyFile_DegradesToNull()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ws-emptyfile");
            File.WriteAllText(home.Path("desktop-window-state.json"), "");

            Assert.Null(WindowState.LoadWindowFrame("workspace"));
        }
    }

    [Fact]
    public void LoadWindowFrame_NullWindowsObject_DegradesToNull()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ws-nullwindows");
            File.WriteAllText(home.Path("desktop-window-state.json"), """{ "version": 1, "windows": null }""");

            Assert.Null(WindowState.LoadWindowFrame("workspace"));
        }
    }

    [Fact]
    public void SaveWindowFrame_WritesCamelCaseShape()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ws-camel");

            SaveAndAwait("workspace", new WindowFrame(7, 8, 1280, 720));

            var path = home.Path("desktop-window-state.json");
            Assert.True(File.Exists(path));

            using var doc = JsonDocument.Parse(File.ReadAllText(path));
            var root = doc.RootElement;

            Assert.Equal(1, root.GetProperty("version").GetInt32());

            var windows = root.GetProperty("windows");
            var frame = windows.GetProperty("workspace");
            Assert.Equal(7, frame.GetProperty("x").GetInt32());
            Assert.Equal(8, frame.GetProperty("y").GetInt32());
            Assert.Equal(1280, frame.GetProperty("width").GetInt32());
            Assert.Equal(720, frame.GetProperty("height").GetInt32());

            Assert.False(frame.TryGetProperty("Width", out _));
        }
    }

    [Fact]
    public void SaveWindowFrame_PreservesOtherIdsWhenUpdatingOne()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("ws-preserve");

            var dash = new WindowFrame(50, 60, 900, 700);
            SaveAndAwait("dashboard", dash);

            var ws = new WindowFrame(0, 0, 1200, 800);
            SaveAndAwait("workspace", ws);

            Assert.Equal(dash, WindowState.LoadWindowFrame("dashboard"));
            Assert.Equal(ws, WindowState.LoadWindowFrame("workspace"));
        }
    }

    [Fact]
    public void SaveWindowFrame_CreatesHomeDirectoryIfMissing()
    {
        lock (TestEnv.EnvGate)
        {
            var parent = TestEnv.NewTempDir("ws-mkdir");
            var missingHome = System.IO.Path.Combine(parent, "nested", "home");
            try
            {
                using var env = new EnvScope("SIGMASHAKE_HOME", "SIGMASHAKE_DIR");
                env.Set("SIGMASHAKE_DIR", null);
                env.Set("SIGMASHAKE_HOME", missingHome);

                Assert.False(Directory.Exists(missingHome));

                SaveAndAwait("workspace", new WindowFrame(0, 0, 800, 600));

                Assert.True(File.Exists(System.IO.Path.Combine(missingHome, "desktop-window-state.json")));
            }
            finally
            {
                TestEnv.TryDeleteDir(parent);
            }
        }
    }
}
