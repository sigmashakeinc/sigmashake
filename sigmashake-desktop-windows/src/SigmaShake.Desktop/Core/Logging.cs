using System.Globalization;

namespace SigmaShake.Desktop.Core;

public static class Logging
{
    private static readonly object Gate = new();

    private static readonly TimeSpan RedactTimeout = TimeSpan.FromMilliseconds(100);

    private const System.Text.RegularExpressions.RegexOptions ReOptions =
        System.Text.RegularExpressions.RegexOptions.CultureInvariant
        | System.Text.RegularExpressions.RegexOptions.NonBacktracking;

    private const string Words =
        "token|access_token|id_token|refresh_token|session_token|ssg_token|license|key|api_key|apikey|api-key|"
        + "accesskey|access_key|access-key|privatekey|private_key|private-key|secret|password|passwd|pwd|"
        + "credential|authorization|auth|signature|bearer|jwt";

    internal static string FoldWord(string word)
    {
        var sb = new System.Text.StringBuilder(word.Length * 5);
        foreach (char raw in word)
        {
            char c = char.ToLowerInvariant(raw);
            if (c is >= 'a' and <= 'z')
            {
                sb.Append('[').Append(c).Append(char.ToUpperInvariant(c));
                if (c == 'k')
                {
                    sb.Append("\\u212A");
                }
                else if (c == 's')
                {
                    sb.Append("\\u017F");
                }

                sb.Append(']');
            }
            else
            {
                sb.Append(raw);
            }
        }

        return sb.ToString();
    }

    internal static string FoldWordTree(IReadOnlyList<string> words)
    {
        bool endsHere = false;
        var order = new List<char>();
        var rest = new Dictionary<char, List<string>>();
        foreach (string w in words)
        {
            if (w.Length == 0)
            {
                endsHere = true;
                continue;
            }

            char c = char.ToLowerInvariant(w[0]);
            if (!rest.TryGetValue(c, out var tails))
            {
                tails = new List<string>();
                rest[c] = tails;
                order.Add(c);
            }

            tails.Add(w.Substring(1));
        }

        if (order.Count == 0)
        {
            return "";
        }

        var branches = new List<string>(order.Count);
        foreach (char c in order)
        {
            branches.Add(FoldWord(c.ToString()) + FoldWordTree(rest[c]));
        }

        string body = string.Join("|", branches);
        if (branches.Count > 1 || endsHere)
        {
            body = "(?:" + body + ")";
        }

        return endsHere ? body + "?" : body;
    }

    private static readonly string FoldedWords = FoldWordTree(Words.Split('|'));
    private static readonly string FoldedBearer = FoldWord("Bearer");

    private const string NameClass = @"[A-Za-z0-9_.\-\u0080-￿]";
    private const string SegClass = @"[A-Za-z0-9\u0080-￿]";
    private const string Sep1 = @"(?<s>^|[^A-Za-z0-9_])";
    private const string Sep2 = @"(?<s>^|[^A-Za-z0-9_.\-\u0080-￿])";
    private const string Sep5 = @"(?<s>^|[^A-Za-z0-9_\-\u0080-￿])";

    private static readonly string BearerPattern =
        Sep1 + @"(?<k>" + FoldedBearer + @"[ \t]+)[A-Za-z0-9._~+/=\-]+";

    private static string BuildPairPattern(string tailQuantifier) =>
        Sep2 + @"(?<k>(?<n>" + NameClass + @"*(?:" + FoldedWords + @")" + NameClass + tailQuantifier + @")=)"
        + @"(?<v>""[^""\n]*""?|'[^'\n]*'?|[^&\t\n\f\r ""'<>]+)";

    private static readonly string PairPattern = BuildPairPattern("*");

    private static readonly string JsonPattern =
        @"(?<k>""" + NameClass + @"*(?:" + FoldedWords + @")" + NameClass + @"*""[ \t]*:[ \t]*)"
        + @"(?<v>""(?:[^""\\\n]|\\[^\n])*""?|[^ \t\n\f\r,}\]""]+)";

    private static readonly string ColonPattern =
        Sep5 + @"(?<k>(?<n>(?:" + SegClass + @"+[-_])*(?:" + FoldedWords + @")(?:[-_]" + SegClass + @"+)*)"
        + @"[ \t]*:[ \t]*(?:(?:" + FoldWord("bearer|basic") + @")[ \t]+)?)"
        + @"(?<v>""[^""\n]*""?|'[^'\n]*'?|[^ \t\n\f\r""'<>,;&]+)";

    private const string JwtPattern =
        @"(?<s>^|[^A-Za-z0-9_])(?<j>eyJ[A-Za-z0-9_\-]{5,}(?:\.[A-Za-z0-9_\-]*){0,2})";

    private const int MaxLineBytes = 8192;
    private const int CutBackBytes = 256;
    private const string TruncatedMarker = " [line truncated]";
    private const string TimedOutText = "[log line withheld: redaction timed out]";
    private const string UnavailableText = "[log line withheld: redaction unavailable]";

    private static readonly System.Text.RegularExpressions.Regex[]? Matchers;
    private static readonly string? InitError;
    private static int _initErrorLogged;

    internal const string NonBacktrackingSizeKey = "REGEX_NONBACKTRACKING_MAX_AUTOMATA_SIZE";
    internal const int NonBacktrackingSizeLimit = 4000;

    static Logging()
    {
        AppContext.SetData(NonBacktrackingSizeKey, NonBacktrackingSizeLimit);
        Matchers = TryBuildMatchers(null, out InitError);
        if (Matchers is null)
        {
            return;
        }

        try
        {
            Redact("warm-up Authorization=Bearer abcdefgh12 token=x password: a b {\"key\":\"v\"} eyJabcdef.eyJabcdef.x", Matchers);
        }
        catch
        {
        }
    }

    internal static System.Text.RegularExpressions.Regex[]? TryBuildMatchers(string? pairPatternOverride, out string? error)
    {
        try
        {
            var set = new[]
            {
                new System.Text.RegularExpressions.Regex(BearerPattern, ReOptions, RedactTimeout),
                new System.Text.RegularExpressions.Regex(pairPatternOverride ?? PairPattern, ReOptions, RedactTimeout),
                new System.Text.RegularExpressions.Regex(JsonPattern, ReOptions, RedactTimeout),
                new System.Text.RegularExpressions.Regex(ColonPattern, ReOptions, RedactTimeout),
                new System.Text.RegularExpressions.Regex(JwtPattern, ReOptions, RedactTimeout),
            };
            error = null;
            return set;
        }
        catch (Exception e)
        {
            error = e.GetType().Name + ": " + e.Message;
            return null;
        }
    }

    internal static System.Text.RegularExpressions.Regex[]? MatcherSet => Matchers;

    internal static string? MatcherInitError => InitError;

    internal static string PairPatternWithTail(int tail)
    {
        if (tail < 0)
        {
            throw new ArgumentOutOfRangeException(nameof(tail));
        }

        return BuildPairPattern("{0," + tail.ToString(CultureInfo.InvariantCulture) + "}");
    }

    internal static string PairPatternText => PairPattern;

    internal static string CredentialWords => Words;

    private static string CapLine(string line, out bool truncated)
    {
        truncated = false;

        if (line.Length * 3 <= MaxLineBytes
            || System.Text.Encoding.UTF8.GetByteCount(line) <= MaxLineBytes)
        {
            return line;
        }

        truncated = true;
        string prefix = line.Length > MaxLineBytes ? line.Substring(0, MaxLineBytes) : line;
        byte[] bytes = System.Text.Encoding.UTF8.GetBytes(prefix);
        int keep = MaxLineBytes;
        int tailStart = MaxLineBytes - CutBackBytes;
        int cut = bytes.AsSpan(tailStart, CutBackBytes).LastIndexOfAny((byte)' ', (byte)'\t');
        if (cut >= 0)
        {
            keep = tailStart + cut;
        }

        return System.Text.Encoding.UTF8.GetString(bytes, 0, keep);
    }

    public static string Redact(string? text) => Redact(text, Matchers);

    internal static string Redact(string? text, System.Text.RegularExpressions.Regex[]? matchers)
    {
        if (string.IsNullOrEmpty(text))
        {
            return text ?? "";
        }

        if (matchers is null)
        {
            return UnavailableText;
        }

        var carry = default(Carry);
        if (text.IndexOf('\n') < 0)
        {
            return RedactLine(DropTrailingCr(text), matchers, ref carry);
        }

        var lines = text.Split('\n');
        for (int i = 0; i < lines.Length; i++)
        {
            lines[i] = RedactLine(DropTrailingCr(lines[i]), matchers, ref carry);
        }

        return string.Join("\n", lines);
    }

    private static string DropTrailingCr(string line) =>
        line.Length > 0 && line[line.Length - 1] == '\r' ? line.Substring(0, line.Length - 1) : line;

    private const string RedactedText = "[redacted]";

    private const int MaxCarryLines = 64;

    private struct Carry
    {
        public bool Active;
        public bool Json;
        public char Quote;
        public int Left;
    }

    private enum Stage
    {
        Pair,
        Json,
        Colon,
    }

    private static string RedactLine(string line, System.Text.RegularExpressions.Regex[] m, ref Carry carry)
    {
        if (line.Length == 0 && !carry.Active)
        {
            return line;
        }

        try
        {
            var s = CapLine(line, out bool truncated);
            string head = "";
            if (carry.Active)
            {
                int close = CloseIndex(s, carry);
                if (close < 0)
                {
                    carry.Left--;
                    if (carry.Left <= 0)
                    {
                        carry = default;
                    }

                    return RedactedText;
                }

                carry = default;
                head = RedactedText;
                s = s.Substring(close + 1);
            }

            s = m[0].Replace(s, "${s}${k}[redacted]");
            s = ApplyStage(m[1], s, Stage.Pair, ref carry);
            s = ApplyStage(m[2], s, Stage.Json, ref carry);
            s = ApplyStage(m[3], s, Stage.Colon, ref carry);
            s = m[4].Replace(s, "${s}[redacted-jwt]");
            return head + (truncated ? s + TruncatedMarker : s);
        }
        catch (System.Text.RegularExpressions.RegexMatchTimeoutException)
        {
            carry = default;
            return TimedOutText;
        }
    }

    private static int CloseIndex(string s, Carry carry)
    {
        if (!carry.Json)
        {
            return s.IndexOf(carry.Quote);
        }

        for (int i = 0; i < s.Length; i++)
        {
            if (s[i] == '"' && BackslashesBefore(s, i) % 2 == 0)
            {
                return i;
            }
        }

        return -1;
    }

    private static int BackslashesBefore(string s, int index)
    {
        int n = 0;
        for (int i = index - 1; i >= 0 && s[i] == '\\'; i--)
        {
            n++;
        }

        return n;
    }

    private static bool IsOpenQuoted(string v) =>
        v.Length > 0 && (v[0] == '"' || v[0] == '\'') && (v.Length == 1 || v[v.Length - 1] != v[0]);

    private static bool IsOpenJsonString(string v) =>
        v.Length > 0 && v[0] == '"' && !(v.Length >= 2 && v[v.Length - 1] == '"' && BackslashesBefore(v, v.Length - 1) % 2 == 0);

    private static string FoldName(string name)
    {
        var sb = new System.Text.StringBuilder(name.Length);
        foreach (char c in name)
        {
            sb.Append(c switch
            {
                >= 'A' and <= 'Z' => (char)(c + 32),
                'K' => 'k',
                'ſ' => 's',
                _ => c,
            });
        }

        return sb.ToString();
    }

    private static bool IsPasswordClass(string folded) =>
        folded.Contains("password", StringComparison.Ordinal)
        || folded.Contains("passwd", StringComparison.Ordinal)
        || folded.Contains("pwd", StringComparison.Ordinal)
        || folded.Contains("secret", StringComparison.Ordinal)
        || folded.Contains("credential", StringComparison.Ordinal);

    private static bool IsWord3(char c) =>
        c is not (' ' or '\t' or '\n' or '\f' or '\r' or '=' or '&' or '"' or '\'' or '<' or '>' or ':');

    private static int TakeWords(string s, int from, int max)
    {
        int taken = from;
        int p = from;
        for (int n = 0; n < max; n++)
        {
            int q = p;
            while (q < s.Length && (s[q] == ' ' || s[q] == '\t'))
            {
                q++;
            }

            if (q == p)
            {
                break;
            }

            int w = q;
            while (w < s.Length && IsWord3(s[w]))
            {
                w++;
            }

            if (w == q || (w < s.Length && (s[w] == '=' || s[w] == ':')))
            {
                break;
            }

            taken = w;
            p = w;
        }

        return taken;
    }

    private static string ApplyStage(System.Text.RegularExpressions.Regex re, string s, Stage stage, ref Carry carry)
    {
        var match = re.Match(s);
        if (!match.Success)
        {
            return s;
        }

        var sb = new System.Text.StringBuilder(s.Length + 32);
        int pos = 0;
        bool lastOpen = false;
        string lastValue = "";
        while (match.Success)
        {
            sb.Append(s, pos, match.Index - pos);
            string v = match.Groups["v"].Value;
            int end = match.Index + match.Length;
            if (stage == Stage.Json)
            {
                sb.Append(match.Groups["k"].Value).Append('"').Append(RedactedText).Append('"');
                lastOpen = IsOpenJsonString(v);
            }
            else
            {
                sb.Append(match.Groups["s"].Value).Append(match.Groups["k"].Value).Append(RedactedText);
                lastOpen = IsOpenQuoted(v);
                if (!lastOpen && v.Length > 0 && v[0] != '"' && v[0] != '\'')
                {
                    string name = FoldName(match.Groups["n"].Value);
                    if (IsPasswordClass(name))
                    {
                        end = TakeWords(s, end, int.MaxValue);
                    }
                    else if (stage == Stage.Pair
                        && name.Contains("authorization", StringComparison.Ordinal)
                        && FoldName(v) == "basic")
                    {
                        end = TakeWords(s, end, 1);
                    }
                }
            }

            lastValue = v;
            pos = end;
            match = match.NextMatch();
            while (match.Success && match.Index < pos)
            {
                match = match.NextMatch();
            }
        }

        sb.Append(s, pos, s.Length - pos);
        if (lastOpen)
        {
            carry = new Carry
            {
                Active = true,
                Json = stage == Stage.Json,
                Quote = lastValue[0],
                Left = MaxCarryLines,
            };
        }

        return sb.ToString();
    }

    public static void Log(string line) => LogWith(line, Matchers, InitError, ref _initErrorLogged);

    internal static void LogWith(string line, System.Text.RegularExpressions.Regex[]? matchers, string? initError, ref int initErrorLogged)
    {
        try
        {
            if (matchers is null && Interlocked.Exchange(ref initErrorLogged, 1) == 0)
            {
                AppendRecord("redaction init failed: " + (initError ?? "unknown error"));
            }

            AppendRecord(Redact(line, matchers));
        }
        catch
        {
        }
    }

    private static void AppendRecord(string line)
    {
        string path = LogFilePathForToday();

        string? dir = Path.GetDirectoryName(path);
        if (!string.IsNullOrEmpty(dir))
        {
            Directory.CreateDirectory(dir);
        }

        string stamp = DateTime.UtcNow.ToString("yyyy-MM-ddTHH:mm:ss.fffZ", CultureInfo.InvariantCulture);
        string record = $"[{stamp}] {line}\n";

        lock (Gate)
        {
            File.AppendAllText(path, record);
        }
    }

    public static string LogFilePathForToday()
    {
        string day = DateTime.UtcNow.ToString("yyyy-MM-dd", CultureInfo.InvariantCulture);
        return Path.Combine(Paths.SigmashakeHome(), $"desktop.{day}.log");
    }
}
