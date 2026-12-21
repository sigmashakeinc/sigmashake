namespace SigmaShake.Desktop.Core;

internal sealed class InitOnce
{
    private Task? _task;

    internal bool Started => _task is not null;

    internal async Task RunAsync(Func<Task> start)
    {
        var task = _task ??= start();
        try
        {
            await task.ConfigureAwait(true);
        }
        catch
        {
            if (ReferenceEquals(_task, task))
            {
                _task = null;
            }

            throw;
        }
    }

    internal void Reset() => _task = null;
}
