namespace SigmaShake.Desktop.Update;

internal static class RollbackFlow
{
    internal const string Title = "Roll Back SigmaShake Desktop";
    internal const string StoreText =
        "This install is managed by the Microsoft Store. SigmaShake Desktop cannot replace its own files here.\n\nUse the Store to go back to an earlier version.";
    internal const string FailedPrefix = "Nothing was changed.\n\n";

    internal static string ConfirmText(string previousVersion, string currentVersion) =>
        $"Go back to version {previousVersion}? You have version {currentVersion}.\n\nSigmaShake Desktop quits when the rollback is done. Open it again to use the old version.";

    internal static string DoneText(string previousVersion) =>
        $"Restored version {previousVersion}. SigmaShake Desktop quits now. Open it again to use that version.";

    internal static bool Run(
        bool packaged,
        string currentVersion,
        Func<RollbackResult> check,
        Func<RollbackResult> perform,
        Func<string, string, bool> confirm,
        Action<string, bool> show)
    {
        if (packaged)
        {
            show(StoreText, false);
            return false;
        }

        var checkResult = check();
        if (checkResult.Outcome != RollbackOutcome.WouldRestore)
        {
            show(FailedPrefix + checkResult.Message, true);
            return false;
        }

        var previous = checkResult.State?.PreviousVersion ?? "";
        if (!confirm(Title, ConfirmText(previous, currentVersion)))
        {
            return false;
        }

        var result = perform();
        if (result.Outcome != RollbackOutcome.Restored)
        {
            show(FailedPrefix + result.Message, true);
            return false;
        }

        show(DoneText(result.State?.PreviousVersion ?? previous), false);
        return true;
    }
}
