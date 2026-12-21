using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Ui;

namespace SigmaShake.Desktop.Update;

internal sealed record OssNoticeContent(string Id, string Text);

internal static class OssNotice
{
    internal const string BuiltInId = "oss-2026-12";

    internal const string SourceUrl = "https://github.com/sigmashakeinc/sigmashake";

    internal const string BuiltInText =
        "SigmaShake is now open source (Apache-2.0) and free. No license or subscription is needed. "
        + "Source and releases: " + SourceUrl;

    internal const string Title = "SigmaShake is open source";

    internal const int MaxIdLength = 64;

    internal const int MaxTextLength = 400;

    internal static OssNoticeContent BuiltIn => new(BuiltInId, BuiltInText);

    internal static OssNoticeContent? Validate(string? id, string? text)
    {
        var cleanId = (id ?? "").Trim();
        var cleanText = (text ?? "").Trim();
        if (cleanId.Length == 0 || cleanId.Length > MaxIdLength)
        {
            return null;
        }

        foreach (var c in cleanId)
        {
            var ok = (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
                     || c == '.' || c == '-' || c == '_';
            if (!ok)
            {
                return null;
            }
        }

        if (cleanText.Length == 0 || cleanText.Length > MaxTextLength)
        {
            return null;
        }

        foreach (var c in cleanText)
        {
            if (char.IsControl(c))
            {
                return null;
            }
        }

        return new OssNoticeContent(cleanId, cleanText);
    }

    internal static bool ShowOnce(
        OssNoticeContent notice,
        Func<string, bool> alreadyShown,
        Action<string> markShown,
        Action<string, string> show)
    {
        if (alreadyShown(notice.Id))
        {
            return false;
        }

        show(Title, notice.Text);
        markShown(notice.Id);
        return true;
    }

    internal static bool ShowBuiltInOnce(Action<string, string>? show = null) =>
        ShowOnce(
            BuiltIn,
            UpdateState.NoticeAlreadyShown,
            UpdateState.MarkNoticeShown,
            show ?? Toasts.ShowNotification);
}
