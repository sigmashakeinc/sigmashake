using System.Diagnostics;
using System.Net.Http;
using System.Text;
using System.Text.Json;
using System.Text.RegularExpressions;

using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Models;

namespace SigmaShake.Desktop.Rpc;

public sealed record InitPlanResult(bool Ok, WizardInitPlan? Plan, string? EquivalentCommand, string? Error);

public sealed record RunInstallResult(
    bool Ok,
    string? Error,
    string? Log,
    string? EquivalentCommand,
    List<string>? HubInstalled,
    List<string>? HubFailed);

public sealed record HubRulesetsResult(bool Ok, List<HubRulesetDto>? Rulesets, string? Error);

public readonly record struct AdapterDetection(bool Detected, bool Healthy);

internal readonly record struct SsgCapture(bool Ok, int? Code, string Out, string? SpawnError);

public static class SsgCli
{
    public static readonly Regex HubRulesetIdRe =
        new("^[a-z0-9][a-z0-9-]{0,62}$", RegexOptions.IgnoreCase | RegexOptions.Compiled);

    internal const int MaxHubCategories = 128;
    internal const int MaxHubCategoryIdLength = 128;
    internal const long MaxJsonSafeInteger = 9007199254740991L;

    internal const int MaxHubTitleLength = 256;
    internal const int MaxHubAuthorLength = 128;
    internal const int MaxHubTechnologies = 64;
    internal const int MaxHubTechnologyLength = 64;

    internal const int MaxHubRulesets = 500;
    internal const int MaxHubRulesetIdLength = 128;

    public static async Task<InitPlanResult> BuildInitPlanAsync(
        string projectDir, string? client, bool noSmart, bool noRules, bool noSelfProtection,
        bool noDevkit = false)
    {
        var ssg = SsgPath.ResolveSsgBinary();
        if (ssg is null)
            return new InitPlanResult(false, null, null, "ssg binary not found");

        var cliArgs = new List<string> { "init", "--json", "--dry-run", "--no-autostart" };
        if (noDevkit) cliArgs.Add("--no-devkit");
        if (noSmart) cliArgs.Add("--no-smart");
        if (noRules) cliArgs.Add("--no-rules");
        if (noSelfProtection) cliArgs.Add("--no-self-protection");
        if (!string.IsNullOrEmpty(client)) cliArgs.Add($"--client={client}");

        var equivalentCommand = $"ssg {string.Join(" ", cliArgs)}";

        var cap = await RunSsgCaptureSplitAsync(ssg, cliArgs, projectDir, "ssg init --json --dry-run");
        if (cap.SpawnError is not null)
            return new InitPlanResult(false, null, equivalentCommand, cap.SpawnError);
        if (cap.Code != 0)
        {
            var msg = cap.Stderr.Trim();
            return new InitPlanResult(false, null, equivalentCommand,
                msg.Length > 0 ? msg : $"ssg exited {cap.Code}");
        }
        try
        {
            var parsed = JsonSerializer.Deserialize<WizardInitPlan>(cap.Stdout, Json.Options);
            if (parsed is null)
                return new InitPlanResult(false, null, equivalentCommand, "Failed to parse ssg init JSON: null");
            return new InitPlanResult(true, parsed, equivalentCommand, null);
        }
        catch (Exception e)
        {
            return new InitPlanResult(false, null, equivalentCommand,
                $"Failed to parse ssg init JSON: {e.Message}");
        }
    }

    public static async Task<RunInstallResult> RunInstallAsync(
        string projectDir,
        string? client,
        bool noSmart,
        bool noRules,
        bool noSelfProtection,
        bool acceptTerms,
        IReadOnlyList<string> hubRulesets,
        bool removeDesktopShortcut,
        bool? startAtLogin,
        int? dashboardPort,
        Func<bool, (string method, string message)>? setAutostart,
        bool noDevkit = false)
    {
        var ssg = SsgPath.ResolveSsgBinary();
        if (ssg is null)
            return new RunInstallResult(false, "ssg binary not found", null, null, null, null);
        if (!Directory.Exists(projectDir))
            return new RunInstallResult(false, $"Directory does not exist: {projectDir}", null, null, null, null);

        var cliArgs = new List<string> { "init", "--yes", "--no-autostart" };
        if (noDevkit) cliArgs.Add("--no-devkit");
        if (noSmart) cliArgs.Add("--no-smart");
        if (noRules) cliArgs.Add("--no-rules");
        if (noSelfProtection) cliArgs.Add("--no-self-protection");
        if (acceptTerms) cliArgs.Add("--accept-terms");
        if (!string.IsNullOrEmpty(client)) cliArgs.Add($"--client={client}");

        var equivalentCommand = $"ssg {string.Join(" ", cliArgs)}";
        Logging.Log($"runInstall: {equivalentCommand} (cwd={projectDir})");

        var init = await RunSsgCaptureAsync(ssg, cliArgs, projectDir, "ssg init");
        if (init.SpawnError is not null)
            return new RunInstallResult(false, init.SpawnError, null, equivalentCommand, null, null);
        if (!init.Ok)
        {
            var err = init.Out.Length > 0 ? init.Out : $"ssg init exited {init.Code}";
            return new RunInstallResult(false, err, init.Out, equivalentCommand, null, null);
        }

        var log = init.Out;
        var hubInstalled = new List<string>();
        var hubFailed = new List<string>();

        var hubRulesPath = Path.Combine(Paths.SigmashakeHome(), "rules");
        foreach (var id in hubRulesets)
        {
            if (!HubRulesetIdRe.IsMatch(id))
            {
                hubFailed.Add(id);
                continue;
            }
            var pull = await RunSsgCaptureAsync(
                ssg,
                new[] { "hub", "pull", id, $"--path={hubRulesPath}" },
                projectDir,
                $"ssg hub pull {id}");
            var pullBody = pull.Out.Length > 0 ? pull.Out : (pull.SpawnError ?? "");
            log += $"\n\n$ ssg hub pull {id} --path={hubRulesPath}\n{pullBody}";
            if (pull.Ok && pull.SpawnError is null) hubInstalled.Add(id);
            else hubFailed.Add(id);
        }

        if (hubInstalled.Count > 0)
        {
            var reloadDetail = await ForceDaemonRulesReloadAsync(dashboardPort);
            log += $"\n\n$ force daemon rules reload\n{reloadDetail}";
        }

        if (removeDesktopShortcut)
        {
            var removed = RemoveWindowsDesktopShortcut();
            if (removed.Attempted)
                log += $"\n\n$ remove desktop shortcut\n{removed.Detail}";
        }

        if (startAtLogin is bool enable && setAutostart is not null)
        {
            try
            {
                var (method, message) = setAutostart(enable);
                log += $"\n\n$ autostart {(enable ? "enable" : "disable")}\n{method}: {message}";
            }
            catch (Exception e)
            {
                log += $"\n\n$ autostart {(enable ? "enable" : "disable")}\nfailed: {e.Message}";
            }
        }

        return new RunInstallResult(true, null, log.Trim(), equivalentCommand, hubInstalled, hubFailed);
    }

    public static (bool Attempted, string Detail) RemoveWindowsDesktopShortcut()
    {
        var userProfile = Environment.GetEnvironmentVariable("USERPROFILE")
            ?? Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
        var desktopLnk = Path.Combine(userProfile, "Desktop", "SigmaShake Desktop.lnk");
        try
        {
            if (!File.Exists(desktopLnk))
                return (true, $"not present: {desktopLnk}");
            File.Delete(desktopLnk);
            return (true, $"removed: {desktopLnk}");
        }
        catch (Exception e)
        {
            return (true, $"failed to remove {desktopLnk}: {e.Message}");
        }
    }

    public static async Task<HubRulesetsResult> ListHubRulesetsAsync(string? query)
    {
        var ssg = SsgPath.ResolveSsgBinary();
        if (ssg is null)
            return new HubRulesetsResult(false, null, "ssg binary not found");

        var cliArgs = new List<string> { "hub", "search" };
        if (!string.IsNullOrWhiteSpace(query)) cliArgs.Add(query!.Trim());
        cliArgs.Add("--json");

        var cap = await RunSsgCaptureSplitAsync(ssg, cliArgs, null, "ssg hub search --json");
        if (cap.SpawnError is not null)
            return new HubRulesetsResult(false, null, cap.SpawnError);
        if (cap.Code != 0)
        {
            var msg = cap.Stderr.Trim();
            return new HubRulesetsResult(false, null,
                msg.Length > 0 ? msg : $"ssg hub search exited {cap.Code}");
        }
        try
        {
            var rulesets = new List<HubRulesetDto>();
            using var doc = JsonDocument.Parse(cap.Stdout);
            if (doc.RootElement.ValueKind == JsonValueKind.Array)
            {
                foreach (var r in doc.RootElement.EnumerateArray())
                {
                    if (rulesets.Count >= MaxHubRulesets) break;
                    if (r.ValueKind != JsonValueKind.Object) continue;
                    if (!r.TryGetProperty("id", out var idEl) || idEl.ValueKind != JsonValueKind.String)
                        continue;
                    var id = idEl.GetString() ?? "";
                    if (id.EnumerateRunes().Count() > MaxHubRulesetIdLength) continue;
                    rulesets.Add(new HubRulesetDto
                    {
                        Id = id,
                        Title = TruncateRunes(GetString(r, "title") ?? id, MaxHubTitleLength),
                        Author = TruncateRunes(GetString(r, "author") ?? "unknown", MaxHubAuthorLength),
                        Technologies = GetHubTechnologies(r),
                        RuleCount = GetCount(r, "rule_count"),
                        DownloadCount = GetCount(r, "download_count"),
                        Categories = GetCategories(r),
                    });
                }
            }
            return new HubRulesetsResult(true, rulesets, null);
        }
        catch (Exception e)
        {
            return new HubRulesetsResult(false, null, $"Failed to parse hub search JSON: {e.Message}");
        }
    }

    public static async Task<Dictionary<string, AdapterDetection>> DetectAgentsAsync()
    {
        var map = new Dictionary<string, AdapterDetection>();
        var ssg = SsgPath.ResolveSsgBinary();
        if (ssg is null) return map;

        var cap = await RunSsgCaptureAsync(ssg, new[] { "init", "--list" }, null, "ssg init --list");
        if (cap.SpawnError is not null) return map;

        var combined = cap.Out;
        foreach (var line in Regex.Split(combined, "\r?\n"))
        {
            var m = LineMarkerRe.Match(line);
            if (!m.Success || m.Groups[1].Value.Length == 0) continue;
            var id = m.Groups[1].Value;
            if (!AgentMeta.All.Any(a => a.Id == id)) continue;
            var tag = m.Groups[2].Value.ToLowerInvariant();
            var detected = tag.Contains("detected");
            var healthy = detected && !tag.Contains("unhealthy");
            map[id] = new AdapterDetection(detected, healthy);
        }
        return map;
    }

    private static readonly Regex LineMarkerRe =
        new(@"^\s*([\w\-]+)(\s+\[detected(?:,\s*unhealthy)?\s*✓?\s*\])?", RegexOptions.Compiled);

    public static async Task<string> ForceDaemonRulesReloadAsync(int? dashboardPort)
    {
        if (dashboardPort is not int port)
            return "skipped: daemon not yet up";
        try
        {
            var token = TokenReader.ReadToken();
            using var client = new HttpClient { Timeout = TimeSpan.FromMilliseconds(3000) };
            using var req = new HttpRequestMessage(
                HttpMethod.Post, $"http://127.0.0.1:{port}/api/rules/force-reload");
            req.Content = new StringContent("", Encoding.UTF8, "application/json");
            if (!string.IsNullOrEmpty(token))
                req.Headers.TryAddWithoutValidation("X-SigmaShake-Token", token);
            using var res = await client.SendAsync(req);
            return res.IsSuccessStatusCode
                ? $"ok (HTTP {(int)res.StatusCode})"
                : $"failed: HTTP {(int)res.StatusCode}";
        }
        catch (Exception e)
        {
            return $"failed: {e.Message}";
        }
    }

    internal readonly record struct SplitCapture(
        int? Code, string Stdout, string Stderr, string? SpawnError, bool DidTimeOut = false);

    internal static Func<string, IReadOnlyList<string>, string?, string, Task<SplitCapture>>? CaptureSplitHook;

    internal static Func<string, IReadOnlyList<string>, string?, string,
        IReadOnlyDictionary<string, string>?, Task<SplitCapture>>? CaptureSplitEnvHook;

    internal const string InstallTokenEnv = "SSG_INSTALL_TOKEN";
    internal const string AuthTokenEnv = "SSG_AUTH_TOKEN";

    internal static TimeSpan DrainLimit = TimeSpan.FromSeconds(5);

    private static SplitCapture TimedOut(string label, TimeSpan limit) =>
        new(null, "", "", $"{label} timed out after {(int)limit.TotalSeconds} s", DidTimeOut: true);

    internal static IDictionary<string, string> BuildChildEnvironment(
        IDictionary<string, string> baseEnv, IReadOnlyDictionary<string, string>? overlay)
    {
        var env = new Dictionary<string, string>(baseEnv, StringComparer.OrdinalIgnoreCase);
        if (overlay is null) return env;
        env.Remove(InstallTokenEnv);
        env.Remove(AuthTokenEnv);
        foreach (var kv in overlay) env[kv.Key] = kv.Value;
        return env;
    }

    private static async Task<SsgCapture> RunSsgCaptureAsync(
        string ssg, IReadOnlyList<string> cliArgs, string? cwd, string label)
    {
        var split = await RunSsgCaptureSplitAsync(ssg, cliArgs, cwd, label);
        if (split.SpawnError is not null)
            return new SsgCapture(false, null, "", split.SpawnError);
        var combined = (split.Stdout + split.Stderr).Trim();
        return new SsgCapture(split.Code == 0, split.Code, combined, null);
    }

    internal static async Task<SplitCapture> RunSsgCaptureSplitAsync(
        string ssg, IReadOnlyList<string> cliArgs, string? cwd, string label,
        IReadOnlyDictionary<string, string>? envOverlay = null,
        TimeSpan? timeout = null)
    {
        var envHook = CaptureSplitEnvHook;
        var plainHook = CaptureSplitHook;
        if (envHook is not null || plainHook is not null)
        {
            SplitCapture hooked;
            try
            {
                var pending = envHook is not null
                    ? envHook(ssg, cliArgs, cwd, label, envOverlay)
                    : plainHook!(ssg, cliArgs, cwd, label);
                hooked = timeout is { } hookLimit
                    ? await pending.WaitAsync(hookLimit).ConfigureAwait(false)
                    : await pending.ConfigureAwait(false);
            }
            catch (TimeoutException)
            {
                Logging.Log($"spawn-error label={label} reason=timeout");
                return TimedOut(label, timeout ?? TimeSpan.Zero);
            }
            return hooked;
        }

        if (!File.Exists(ssg))
        {
            var detail = $"{label} failed: executable does not exist at {ssg} — most often "
                + "this means antivirus (Windows Defender / corporate AV) quarantined or removed "
                + "the file after install.";
            Logging.Log($"spawn-error label={label} path={ssg} reason=missing");
            return new SplitCapture(null, "", "", detail);
        }

        var psi = new ProcessStartInfo
        {
            FileName = ssg,
            RedirectStandardInput = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
            UseShellExecute = false,
            CreateNoWindow = true,
            StandardOutputEncoding = Encoding.UTF8,
            StandardErrorEncoding = Encoding.UTF8,
        };
        foreach (var a in cliArgs) psi.ArgumentList.Add(a);
        if (!string.IsNullOrEmpty(cwd)) psi.WorkingDirectory = cwd;

        psi.EnvironmentVariables.Clear();
        foreach (var kv in BuildChildEnvironment(SsgPath.SsgEnv(), envOverlay))
            psi.EnvironmentVariables[kv.Key] = kv.Value;

        var proc = new Process { StartInfo = psi };
        var stdout = new StringBuilder();
        var stderr = new StringBuilder();
        var stdoutEnded = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
        var stderrEnded = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
        var exited = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
        proc.EnableRaisingEvents = true;
        proc.Exited += (_, _) => exited.TrySetResult();
        proc.OutputDataReceived += (_, e) =>
        {
            if (e.Data is null)
            {
                stdoutEnded.TrySetResult();
                return;
            }
            stdout.AppendLine(e.Data);
        };
        proc.ErrorDataReceived += (_, e) =>
        {
            if (e.Data is null) stderrEnded.TrySetResult();
            else stderr.AppendLine(e.Data);
        };

        try
        {
            if (!proc.Start())
            {
                var detail = $"{label} failed: Process.Start returned false for {ssg}";
                Logging.Log(detail);
                return new SplitCapture(null, "", "", detail);
            }
        }
        catch (Exception e)
        {
            var detail = $"{label} failed: {e.Message} (path={ssg}, cwd={cwd ?? "<inherited>"})";
            Logging.Log($"spawn-error label={label}\n  path={ssg}\n  cwd={cwd ?? "<inherited>"}\n  message={e.Message}");
            proc.Dispose();
            return new SplitCapture(null, "", "", detail);
        }

        proc.BeginOutputReadLine();
        proc.BeginErrorReadLine();
        proc.StandardInput.Close();

        try
        {
            if (timeout is { } limit)
            {
                await exited.Task.WaitAsync(limit);
            }
            else
            {
                await exited.Task;
            }
        }
        catch (TimeoutException)
        {
            try
            {
                proc.Kill(entireProcessTree: true);
            }
            catch (Exception e)
            {
                Logging.Log($"spawn-error label={label} reason=timeout-kill-failed message={e.Message}");
            }
            proc.Dispose();
            Logging.Log($"spawn-error label={label} reason=timeout");
            return TimedOut(label, timeout ?? TimeSpan.Zero);
        }

        try
        {
            await Task.WhenAll(stdoutEnded.Task, stderrEnded.Task).WaitAsync(DrainLimit);
        }
        catch (TimeoutException)
        {
            try
            {
                proc.Kill(entireProcessTree: true);
            }
            catch (Exception e)
            {
                Logging.Log($"spawn-error label={label} reason=drain-kill-failed message={e.Message}");
            }
            proc.Dispose();
            Logging.Log($"spawn-error label={label} reason=timeout-drain");
            return TimedOut(label, DrainLimit);
        }
        var code = proc.ExitCode;
        proc.Dispose();

        return new SplitCapture(code, stdout.ToString(), stderr.ToString(), null);
    }

    private static string? GetString(JsonElement obj, string name) =>
        obj.TryGetProperty(name, out var el) && el.ValueKind == JsonValueKind.String
            ? el.GetString()
            : null;

    private static long GetCount(JsonElement obj, string name) =>
        obj.TryGetProperty(name, out var el) && el.ValueKind == JsonValueKind.Number
            && el.TryGetInt64(out var n) && n >= 0 && n <= MaxJsonSafeInteger
            ? n
            : 0;

    private static List<HubRulesetCategoryDto>? GetCategories(JsonElement obj)
    {
        if (!obj.TryGetProperty("categories", out var el) || el.ValueKind != JsonValueKind.Array)
            return null;
        var list = new List<HubRulesetCategoryDto>();
        foreach (var item in el.EnumerateArray())
        {
            if (list.Count >= MaxHubCategories) break;
            if (item.ValueKind != JsonValueKind.Object) continue;
            if (!item.TryGetProperty("id", out var idEl) || idEl.ValueKind != JsonValueKind.String) continue;
            var id = idEl.GetString();
            if (id is null || id.EnumerateRunes().Count() > MaxHubCategoryIdLength) continue;
            if (!item.TryGetProperty("count", out var countEl) || countEl.ValueKind != JsonValueKind.Number) continue;
            if (!countEl.TryGetInt64(out var count) || count < 0 || count > MaxJsonSafeInteger) continue;
            list.Add(new HubRulesetCategoryDto { Id = id, Count = count });
        }
        return list;
    }

    private static List<string> GetHubTechnologies(JsonElement obj)
    {
        var list = new List<string>();
        foreach (var tech in GetStringArray(obj, "technologies"))
        {
            if (list.Count >= MaxHubTechnologies) break;
            list.Add(TruncateRunes(tech, MaxHubTechnologyLength));
        }
        return list;
    }

    private static string TruncateRunes(string s, int maxRunes)
    {
        var units = 0;
        var runes = 0;
        foreach (var rune in s.EnumerateRunes())
        {
            if (runes == maxRunes) return s[..units];
            units += rune.Utf16SequenceLength;
            runes++;
        }
        return s;
    }

    private static List<string> GetStringArray(JsonElement obj, string name)
    {
        var list = new List<string>();
        if (obj.TryGetProperty(name, out var el) && el.ValueKind == JsonValueKind.Array)
        {
            foreach (var item in el.EnumerateArray())
                if (item.ValueKind == JsonValueKind.String && item.GetString() is { } s)
                    list.Add(s);
        }
        return list;
    }
}
