using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Ui;

namespace SigmaShake.Desktop.Rpc;

internal sealed class BlobDownload
{
    internal const int MaxBase64Length = 16_777_216;

    private readonly Func<string, (bool Ok, string? Path, string? Reason)> _choose;
    private readonly Action<string, byte[]> _write;

    public BlobDownload(
        Func<string, (bool Ok, string? Path, string? Reason)>? choose = null,
        Action<string, byte[]>? write = null)
    {
        _choose = choose ?? (name => Dialogs.SaveFile(name, "Save File"));
        _write = write ?? WriteAtomic;
    }

    public string Save(string filename, string contentB64)
    {
        if (contentB64.Length > MaxBase64Length)
        {
            throw new InvalidOperationException("saveBlobDownload: the content is too large (the limit is 16 MiB of base64)");
        }

        var data = Decode(contentB64)
            ?? throw new InvalidOperationException("saveBlobDownload: the content is not valid base64");

        var name = SaveFileName.Sanitize(filename);
        var (ok, path, reason) = _choose(name);
        if (!ok)
        {
            if (reason == "cancelled")
            {
                return "";
            }

            Logging.Log($"saveBlobDownload: the save dialog failed: {reason}");
            throw new InvalidOperationException("saveBlobDownload: the save dialog failed");
        }

        if (string.IsNullOrEmpty(path))
        {
            return "";
        }

        try
        {
            _write(path, data);
        }
        catch (Exception e)
        {
            Logging.Log($"saveBlobDownload: the write failed: {e.GetType().Name}: {e.Message}");
            throw new InvalidOperationException("saveBlobDownload: the file could not be written");
        }

        Logging.Log($"saveBlobDownload: saved {data.Length} bytes");
        return path;
    }

    internal static byte[]? Decode(string text)
    {
        if (text.Any(c => !(char.IsAsciiLetterOrDigit(c) || c is '+' or '/' or '=')))
        {
            return null;
        }

        var buffer = new byte[(text.Length / 4 * 3) + 3];
        return Convert.TryFromBase64String(text, buffer, out var written) && text.Length % 4 == 0
            ? buffer[..written]
            : null;
    }

    private static void WriteAtomic(string path, byte[] data)
    {
        var dir = Path.GetDirectoryName(Path.GetFullPath(path))!;
        var tmp = Path.Combine(dir, $".{Guid.NewGuid():N}.download.tmp");
        try
        {
            File.WriteAllBytes(tmp, data);
            File.Move(tmp, path, overwrite: true);
        }
        finally
        {
            try { File.Delete(tmp); } catch { }
        }
    }
}
