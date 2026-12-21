namespace SigmaShake.Desktop.Rpc;

internal static class RpcLimits
{
    internal const int MaxMessageChars = 256 * 1024;

    internal const int MaxSsfwMessageChars = 16 * 1024 * 1024 + 64 * 1024;

    internal const int BurstRequests = 40;

    internal const double SustainedPerSecond = 20;

    internal static bool IsOversized(string? rawJson) =>
        rawJson is not null && rawJson.Length > MaxMessageChars;

    internal static bool IsOversizedSsfw(string? rawJson) =>
        rawJson is not null && rawJson.Length > MaxSsfwMessageChars;
}

internal sealed class RpcRateLimiter
{
    private readonly object _gate = new();
    private readonly double _capacity;
    private readonly double _refillPerMs;
    private readonly Func<long> _nowMs;
    private double _tokens;
    private long _lastMs;

    public RpcRateLimiter(int capacity, double refillPerSecond, Func<long> nowMs)
    {
        _capacity = capacity;
        _refillPerMs = refillPerSecond / 1000.0;
        _nowMs = nowMs;
        _tokens = capacity;
        _lastMs = nowMs();
    }

    public static RpcRateLimiter CreateDefault() =>
        new(RpcLimits.BurstRequests, RpcLimits.SustainedPerSecond, () => Environment.TickCount64);

    public bool TryAcquire()
    {
        lock (_gate)
        {
            var now = _nowMs();
            var elapsed = Math.Max(0, now - _lastMs);
            _lastMs = now;
            _tokens = Math.Min(_capacity, _tokens + elapsed * _refillPerMs);
            if (_tokens < 1)
            {
                return false;
            }

            _tokens -= 1;
            return true;
        }
    }
}
