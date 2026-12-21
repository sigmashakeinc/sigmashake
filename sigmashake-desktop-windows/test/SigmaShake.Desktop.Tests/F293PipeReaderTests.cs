using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class F293PipeReaderTests
{
    private const int Max = DaemonManager.MaxChildLineBytes;

    private sealed class FillStream : Stream
    {
        private long _left;
        private readonly byte[] _tail;
        private int _tailAt;

        public FillStream(long fillBytes, string tail)
        {
            _left = fillBytes;
            _tail = Encoding.UTF8.GetBytes(tail);
        }

        public override bool CanRead => true;
        public override bool CanSeek => false;
        public override bool CanWrite => false;
        public override long Length => throw new NotSupportedException();
        public override long Position { get => throw new NotSupportedException(); set => throw new NotSupportedException(); }
        public override void Flush() { }
        public override long Seek(long offset, SeekOrigin origin) => throw new NotSupportedException();
        public override void SetLength(long value) => throw new NotSupportedException();
        public override void Write(byte[] buffer, int offset, int count) => throw new NotSupportedException();

        public override int Read(byte[] buffer, int offset, int count) => Read(buffer.AsSpan(offset, count));

        public int Reads { get; private set; }

        public override int Read(Span<byte> buffer)
        {
            Reads++;
            if (_left > 0)
            {
                var n = (int)Math.Min(_left, buffer.Length);
                buffer.Slice(0, n).Fill((byte)'a');
                _left -= n;
                return n;
            }
            var rest = Math.Min(_tail.Length - _tailAt, buffer.Length);
            _tail.AsSpan(_tailAt, rest).CopyTo(buffer);
            _tailAt += rest;
            return rest;
        }

        public override ValueTask<int> ReadAsync(Memory<byte> buffer, CancellationToken cancellationToken = default) =>
            new(Read(buffer.Span));
    }

    private static MemoryStream Bytes(string text) => new(Encoding.UTF8.GetBytes(text));

    private sealed class PiecesStream : Stream
    {
        private readonly byte[] _data;
        private readonly int _piece;
        private int _at;

        public PiecesStream(byte[] data, int piece) { _data = data; _piece = piece; }
        public override bool CanRead => true;
        public override bool CanSeek => false;
        public override bool CanWrite => false;
        public override long Length => _data.Length;
        public override long Position { get => _at; set => throw new NotSupportedException(); }
        public override void Flush() { }
        public override long Seek(long offset, SeekOrigin origin) => throw new NotSupportedException();
        public override void SetLength(long value) => throw new NotSupportedException();
        public override void Write(byte[] buffer, int offset, int count) => throw new NotSupportedException();
        public override int Read(byte[] buffer, int offset, int count)
        {
            var n = Math.Min(Math.Min(_piece, count), _data.Length - _at);
            Array.Copy(_data, _at, buffer, offset, n);
            _at += n;
            return n;
        }
    }

    private static async Task<List<string>> PumpAsync(Stream s)
    {
        var lines = new List<string>();
        await DaemonManager.PumpLinesAsync(s, lines.Add);
        return lines;
    }

    [Fact]
    public async Task F293_OneMebibyteLine_KeepsAtMost8193Bytes_AndReadsEachByteOnce()
    {
        var stream = new FillStream(1 << 20, "\nnext\n");
        var lines = await PumpAsync(stream).WaitAsync(TimeSpan.FromSeconds(60));
        Assert.InRange(stream.Reads, 1, (1 << 20) / 4096 + 4);
        Assert.Equal(2, lines.Count);
        Assert.Equal(Max, lines[0].Length);
        Assert.All(lines[0], c => Assert.Equal('a', c));
        Assert.Equal("next", lines[1]);
    }

    [Fact]
    public async Task F293_SixteenMebibyteLine_RunsInBoundedMemory()
    {
        var before = GC.GetAllocatedBytesForCurrentThread();
        var stream = new FillStream(16L << 20, "\nlast");
        var lines = await PumpAsync(stream).WaitAsync(TimeSpan.FromSeconds(60));
        var allocated = GC.GetAllocatedBytesForCurrentThread() - before;
        Assert.InRange(stream.Reads, 1, (16 << 20) / 4096 + 4);
        Assert.True(allocated < (1 << 20), $"allocated {allocated} bytes");
        Assert.Equal(new[] { new string('a', Max), "last" }, lines);
    }

    [Theory]
    [InlineData(Max - 1, Max - 1)]
    [InlineData(Max, Max)]
    [InlineData(Max + 1, Max)]
    [InlineData(Max + 5000, Max)]
    public async Task F293_LineLengthBoundary(int bytes, int kept)
    {
        var lines = await PumpAsync(Bytes(new string('b', bytes) + "\nx\n"));
        Assert.Equal(2, lines.Count);
        Assert.Equal(kept, lines[0].Length);
        Assert.Equal("x", lines[1]);
    }

    [Fact]
    public async Task F293_CutInsideAMultiByteCharacter_GivesTheReplacementCharacter()
    {
        var lines = await PumpAsync(Bytes(new string('a', Max - 1) + "é\n"));
        Assert.Single(lines);
        Assert.Equal('�', lines[0][^1]);
    }

    [Fact]
    public async Task F293_PartialLastLine_IsGivenAtEndOfStream()
    {
        Assert.Equal(new[] { "one", "two" }, await PumpAsync(Bytes("one\ntwo")));
    }

    [Fact]
    public async Task F293_PartialLastLine_LongerThanTheCap_IsCutAndGiven()
    {
        var lines = await PumpAsync(Bytes("a\n" + new string('z', 20_000)));
        Assert.Equal(2, lines.Count);
        Assert.Equal(Max, lines[1].Length);
    }

    [Fact]
    public async Task F293_EmptyStream_GivesNoLine_AndEmptyLinesAreDropped()
    {
        Assert.Empty(await PumpAsync(Bytes("")));
        Assert.Equal(new[] { "x" }, await PumpAsync(Bytes("\n\nx\n")));
        Assert.Equal(new[] { "x" }, await PumpAsync(Bytes("\r\n\r\nx\r\n\r")));
    }

    [Fact]
    public async Task F293_CarriageReturnBeforeTheNewline_IsRemoved()
    {
        Assert.Equal(new[] { "a", "b", "c" }, await PumpAsync(Bytes("a\r\nb\r\nc\r")));
    }

    [Theory]
    [InlineData(1)]
    [InlineData(3)]
    [InlineData(4096)]
    public async Task F293_ASplitOverManyReads_GivesTheSameLines(int piece)
    {
        var text = "alpha\n" + new string('q', 9000) + "\nété\nomega";
        var whole = await PumpAsync(Bytes(text));
        var split = await PumpAsync(new PiecesStream(Encoding.UTF8.GetBytes(text), piece));
        Assert.Equal(whole, split);
        Assert.Equal(new[] { "alpha", new string('q', Max), "été", "omega" }, whole);
    }

    [Fact]
    public async Task F293_PipeChildOutput_LogsRedactedLines_AndThePartialLastLine()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("f293-pipe");
            var psi = new ProcessStartInfo
            {
                FileName = "cmd.exe",
                Arguments = "/c echo token=S3CRETabcd1234& echo errline 1>&2& <nul set /p =lastpartial",
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardOutput = true,
                RedirectStandardError = true,
            };
            using var child = Process.Start(psi)!;
            var tail = new List<string>();
            DaemonManager.PipeChildOutput(child, "f293", tail);
            Assert.True(child.WaitForExit(4_000));

            var path = Logging.LogFilePathForToday();
            var deadline = Stopwatch.StartNew();
            string text = "";
            while (deadline.Elapsed < TimeSpan.FromSeconds(4))
            {
                text = File.Exists(path) ? TestEnv.ReadAllTextShared(path) : "";
                bool tailed;
                lock (tail) tailed = tail.Count > 0;
                if (tailed && text.Contains("[f293 stdout] lastpartial") && text.Contains("[f293 stderr] errline")) break;
                await Task.Delay(25);
            }
            Assert.Contains("[f293 stdout] token=[redacted]", text);
            Assert.DoesNotContain("S3CRETabcd1234", text);
            Assert.Contains("[f293 stderr] errline", text);
            Assert.Contains("[f293 stdout] lastpartial", text);
            lock (tail) Assert.Contains(tail, s => s.StartsWith("errline", StringComparison.Ordinal));
        }
    }
}
