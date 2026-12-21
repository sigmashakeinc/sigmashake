using System.Text.Json;

using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Models;

namespace SigmaShake.Desktop.Rpc;

public sealed class WizardRpcHandler
{
    internal const int MaxErrorChars = 4000;

    private readonly IWizardHost _host;
    private readonly Func<IReadOnlyList<AgentMetaRecord>> _catalog;
    private readonly TermsSession _terms;

    internal WizardRpcHandler(
        IWizardHost host,
        Func<IReadOnlyList<AgentMetaRecord>>? catalog = null,
        TermsSession? terms = null)
    {
        _host = host;
        _catalog = catalog ?? (() => AgentMeta.All);
        _terms = terms ?? TermsSession.Shared;
    }

    public void Register(IRpcRegistrar reg)
    {
        reg.Register("setProfile", async p =>
        {
            var profile = GetString(p, "profile") ?? "";
            try
            {
                WizardState.Save(s => s.Profile = profile);
            }
            catch (Exception e)
            {
                Logging.Log($"setProfile failed: {e.GetType().Name}: {e.Message}");
                return new { ok = false, error = Truncate(e.Message, MaxErrorChars) };
            }
            return await Ok();
        });

        reg.Register("listAgents", async _ =>
        {
            try
            {
                var catalog = _catalog();
                Dictionary<string, AdapterDetection> detection;
                try
                {
                    detection = await SsgCli.DetectAgentsAsync();
                }
                catch (Exception e)
                {
                    Logging.Log($"listAgents detection failed: {e.Message}");
                    detection = new Dictionary<string, AdapterDetection>();
                }
                var agents = catalog.Select(m => ToDto(m, detection)).ToList();
                return new { ok = true, agents };
            }
            catch (Exception e)
            {
                Logging.Log($"listAgents failed: {e.GetType().Name}: {e.Message}");
                return new { ok = false, agents = new List<AgentMetaDto>(), error = Truncate(e.Message, MaxErrorChars) };
            }
        });

        reg.Register("setAgent", async p =>
        {
            var agent = GetString(p, "agent") ?? "";
            if (AgentMeta.Find(agent) is null)
                return new { ok = false, error = $"Unknown agent: {agent}" };
            WizardState.Save(s => s.Agent = agent);
            return new { ok = true };
        });

        reg.Register("skipAgent", async _ =>
        {
            WizardState.Save(s => s.Agent = null);
            return await Ok();
        });

        reg.Register("finishWizard", async _ =>
        {
            WizardState.Save(s => s.SetupCompleted = true);
            _host.ShowMainWindow("");
            _host.FlushPendingFileOpens();
            _host.CloseWizard();
            return await Ok();
        });

        reg.Register("finishWizardToPath", async p =>
        {
            WizardState.Save(s => s.SetupCompleted = true);
            var path = GetString(p, "path") ?? "/";
            var safePath = path.StartsWith("/") ? path : "/";
            _host.ShowMainWindow(safePath);
            _host.FlushPendingFileOpens();
            _host.CloseWizard();
            return await Ok();
        });

        reg.Register("markComplete", async _ =>
        {
            WizardState.Save(s => s.SetupCompleted = true);
            return await Ok();
        });

        reg.Register("getWizardState", async _ =>
        {
            var s = WizardState.Load();
            return new WizardStateDto
            {
                Profile = s.Profile,
                Agent = s.Agent,
                AuthCompleted = s.AuthCompleted,
                SetupCompleted = s.SetupCompleted,
            };
        });

        reg.Register("getAgentToggles", p =>
        {
            var agentId = GetString(p, "agentId") ?? "";
            return Task.Run<object?>(() => AgentToggles.Get(agentId));
        });

        reg.Register("setAgentToggles", p =>
        {
            var agentId = GetString(p, "agentId") ?? "";
            var changes = p.ValueKind == JsonValueKind.Object && p.TryGetProperty("changes", out var c)
                ? c.Clone()
                : default;
            return Task.Run<object?>(() => AgentToggles.Set(agentId, changes));
        });

        reg.Register("setTermsAccepted", p =>
        {
            var (ok, error) = _terms.Record(GetString(p, "version"));
            return Task.FromResult<object?>(ok ? new { ok = true } : new { ok = false, error });
        });

        reg.Register("listHubRulesets", async p =>
        {
            var query = GetString(p, "query");
            var r = await SsgCli.ListHubRulesetsAsync(query);
            if (r.Ok) return new { ok = true, rulesets = r.Rulesets };
            return new { ok = false, error = r.Error };
        });

        reg.Register("getInitPlan", async p =>
        {
            var projectDir = GetString(p, "projectDir");
            var client = GetString(p, "client");
            var noSmart = GetBool(p, "noSmart") != false;
            var noRules = GetBool(p, "noRules") == true;
            var noSelfProtection = GetBool(p, "selfProtection") == false;
            var noDevkit = GetBool(p, "noDevkit") == true;

            var r = await SsgCli.BuildInitPlanAsync(
                projectDir ?? _host.DefaultProjectDir(), client, noSmart, noRules, noSelfProtection, noDevkit);
            if (r.Ok)
                return new { ok = true, plan = r.Plan, equivalentCommand = r.EquivalentCommand };
            return new { ok = false, error = r.Error, equivalentCommand = r.EquivalentCommand };
        });

        reg.Register("getDefaultProjectDir", async _ =>
        {
            var home = Environment.GetEnvironmentVariable("HOME")
                ?? Environment.GetEnvironmentVariable("USERPROFILE")
                ?? Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
            return new { dir = _host.DefaultProjectDir(), home, cwd = Directory.GetCurrentDirectory() };
        });

        reg.Register("pickDirectory", async p =>
        {
            var startDir = GetString(p, "startDir") ?? _host.DefaultProjectDir();
            var title = GetString(p, "title") ?? "Choose where to set up SigmaShake";
            var (ok, path, reason) = _host.PickDirectory(startDir, title);
            return new { ok, path, reason };
        });

        reg.Register("runInstall", async p =>
        {
            var projectDir = GetString(p, "projectDir");
            var client = GetString(p, "client");
            var noSmart = GetBool(p, "noSmart") == true;
            var noRules = GetBool(p, "noRules") == true;
            var noSelfProtection = GetBool(p, "selfProtection") == false;
            var noDevkit = GetBool(p, "noDevkit") == true;
            var removeDesktopShortcut = GetBool(p, "createShortcut") == false;
            var startAtLogin = GetBool(p, "startAtLogin") == true;
            var acceptTerms = GetBool(p, "acceptTerms") == true;

            if (acceptTerms)
            {
                var (recorded, recordError) = _terms.Record(TermsSession.CurrentVersion);
                if (!recorded)
                {
                    return new { ok = false, error = recordError ?? TermsSession.ErrNotSaved };
                }
            }

            if (!_terms.Accepted)
            {
                Logging.Log("runInstall refused: Apache-2.0 terms not accepted this session");
                return new { ok = false, error = TermsSession.ErrNotAccepted };
            }

            var hubRulesets = GetStringArray(p, "hubRulesets");
            var effectiveDir = string.IsNullOrEmpty(projectDir) ? _host.DefaultProjectDir() : projectDir!;

            var r = await SsgCli.RunInstallAsync(
                effectiveDir,
                client,
                noSmart,
                noRules,
                noSelfProtection,
                acceptTerms: true,
                hubRulesets,
                removeDesktopShortcut,
                startAtLogin,
                _host.DashboardPort,
                setAutostart: enable =>
                {
                    var st = Autostart.SetEnabled(enable);
                    return (st.Method, st.Message);
                },
                noDevkit: noDevkit);

            return new
            {
                ok = r.Ok,
                error = r.Error,
                log = r.Log,
                equivalentCommand = r.EquivalentCommand,
                hubInstalled = r.HubInstalled,
                hubFailed = r.HubFailed,
            };
        });
    }

    private static Task<object?> Ok() => Task.FromResult<object?>(new { ok = true });

    internal static string Truncate(string? text, int max)
    {
        if (string.IsNullOrWhiteSpace(text))
        {
            return "unknown error";
        }
        return text.Length <= max ? text : text[..max];
    }

    private static AgentMetaDto ToDto(AgentMetaRecord m, Dictionary<string, AdapterDetection> detection)
    {
        var has = detection.TryGetValue(m.Id, out var d);
        return new AgentMetaDto
        {
            Id = m.Id,
            DisplayName = m.DisplayName,
            Vendor = m.Vendor,
            Tagline = m.Tagline,
            Accent = m.Accent,
            Glyph = m.Glyph,
            Recommended = m.Recommended,
            Detected = has && d.Detected,
            Healthy = has && d.Healthy,
        };
    }

    private static string? GetString(JsonElement p, string name) =>
        p.ValueKind == JsonValueKind.Object
            && p.TryGetProperty(name, out var el) && el.ValueKind == JsonValueKind.String
            ? el.GetString()
            : null;

    private static bool? GetBool(JsonElement p, string name)
    {
        if (p.ValueKind != JsonValueKind.Object || !p.TryGetProperty(name, out var el))
            return null;
        return el.ValueKind switch
        {
            JsonValueKind.True => true,
            JsonValueKind.False => false,
            _ => null,
        };
    }

    private static List<string> GetStringArray(JsonElement p, string name)
    {
        var list = new List<string>();
        if (p.ValueKind == JsonValueKind.Object
            && p.TryGetProperty(name, out var el) && el.ValueKind == JsonValueKind.Array)
        {
            foreach (var item in el.EnumerateArray())
                if (item.ValueKind == JsonValueKind.String && item.GetString() is { } s)
                    list.Add(s);
        }
        return list;
    }
}
