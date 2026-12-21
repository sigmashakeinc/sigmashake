using System.Text.Json;
using System.Text.Json.Nodes;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Models;

namespace SigmaShake.Desktop.Rpc;

internal static class AgentToggles
{
    internal const int SchemaVersion = 1;
    internal const string FileName = "agent-toggles.json";
    internal const string DefaultToolGroup = "core";

    internal static readonly IReadOnlyList<WizardHookSpec> Hooks = new List<WizardHookSpec>
    {
        new()
        {
            Id = "PreToolUse", Label = "Pre-tool gate",
            Description = "Evaluates every tool call against governance rules before it runs.",
            WhyNeeded = "This is how SSG actually blocks anything. Without it, rules are loaded but never consulted: a rule that denies a destructive command will not stop the call from running.",
            Impact = "required", Metric = "Median eval < 2ms · blocks 100% of denied calls",
        },
        new()
        {
            Id = "PostToolUse", Label = "Post-tool feed",
            Description = "Sends tool results to the dashboard graph after each tool call.",
            WhyNeeded = "Powers the session graph, blocked-commands view, and the dashboard timeline. Without it the dashboard stays empty and audit replay loses tool outputs.",
            Impact = "recommended", Metric = "Powers the session graph + audit replay",
        },
        new()
        {
            Id = "UserPromptSubmit", Label = "Health check",
            Description = "Verifies the ssg daemon is running at the start of each user prompt.",
            WhyNeeded = "If the daemon crashed, every later PreToolUse silently no-ops and the agent runs ungoverned. This hook surfaces \"daemon down\" before you give the agent a new task.",
            Impact = "recommended", Metric = "~1 check per prompt · fails open on daemon down",
        },
        new()
        {
            Id = "SessionStart", Label = "Session start",
            Description = "Emits a session-open audit row and self-heals settings on session startup.",
            WhyNeeded = "Anchors every later audit row to a session. Also re-applies the rules-active banner and repairs settings.json if Claude Code overwrote SSG's hook block.",
            Impact = "recommended", Metric = "Self-heals settings.json · banner shown on launch",
        },
        new()
        {
            Id = "PreCompact", Label = "Pre-compact",
            Description = "Runs before context compaction so governance state is saved.",
            WhyNeeded = "Snapshots pending approvals + active session id before Claude Code compacts the conversation, so post-compact tool calls stay attached to the right audit thread.",
            Impact = "optional", Metric = "Preserves audit continuity across compactions",
        },
        new()
        {
            Id = "SessionEnd", Label = "Session end",
            Description = "Emits a session-close audit row when the session ends.",
            WhyNeeded = "Closes the audit envelope cleanly so the dashboard knows the session ended (vs. crashed). Affects session-duration metrics and the \"active sessions\" counter.",
            Impact = "optional", Metric = "Marks sessions closed in the dashboard",
        },
        new()
        {
            Id = "Stop", Label = "Stop marker",
            Description = "Records a completion marker when the agent finishes a task.",
            WhyNeeded = "Used by the dashboard's session timeline to mark turn boundaries. Lets the analytics view group tool calls by turn instead of treating one long session as a single blob.",
            Impact = "optional", Metric = "Turn boundaries in the session timeline",
        },
        new()
        {
            Id = "SubagentStop", Label = "Subagent stop",
            Description = "Records a completion marker when a spawned subagent finishes.",
            WhyNeeded = "Same as Stop but for Task-spawned subagents. Without it, subagent activity is attributed to the parent and the dashboard's \"agents per session\" count is wrong.",
            Impact = "optional", Metric = "Attributes subagent work correctly",
        },
    };

    internal static readonly IReadOnlyList<WizardMcpToolGroup> ToolGroups = new List<WizardMcpToolGroup>
    {
        new() { Id = "core", Label = "Core" },
        new() { Id = "fleet", Label = "Fleet" },
        new() { Id = "onboarding", Label = "Onboarding" },
        new() { Id = "orch", Label = "Orchestrator" },
        new() { Id = "coder", Label = "Coder Bridge" },
    };

    internal static readonly IReadOnlyList<WizardMcpSpec> Mcp = new List<WizardMcpSpec>
    {
        new()
        {
            Id = "ssg-governance", Label = "SSG Governance MCP",
            ToolGroups = ToolGroups.ToList(),
            WhyNeeded = "For agents without a PreToolUse hook (Cursor, Copilot, …) this MCP is the ONLY way SSG can be consulted — the agent has to call ssg_evaluate itself before running a tool. Disabling it leaves the agent ungoverned.",
            Impact = "required", Metric = "Exposes ssg_evaluate · the only gate for non-Claude agents",
        },
    };

    private static readonly string[] AllHookIds = Hooks.Select(h => h.Id).ToArray();

    internal static readonly IReadOnlyDictionary<string, string[]> HookApplicability =
        new Dictionary<string, string[]>
        {
            ["claude-code"] = AllHookIds,
            ["cursor"] = Array.Empty<string>(),
            ["grok"] = new[] { "PreToolUse", "PostToolUse" },
            ["copilot"] = Array.Empty<string>(),
            ["codex"] = AllHookIds.Where(id => id != "SessionEnd").ToArray(),
            ["antigravity"] = Array.Empty<string>(),
            ["pi"] = Array.Empty<string>(),
            ["aider"] = Array.Empty<string>(),
            ["opencode"] = Array.Empty<string>(),
            ["replit"] = Array.Empty<string>(),
            ["grok-bot"] = Array.Empty<string>(),
            ["generic"] = Array.Empty<string>(),
        };

    internal static readonly IReadOnlyDictionary<string, string[]> McpApplicability =
        new Dictionary<string, string[]>
        {
            ["claude-code"] = Array.Empty<string>(),
            ["cursor"] = new[] { "ssg-governance" },
            ["grok"] = new[] { "ssg-governance" },
            ["copilot"] = new[] { "ssg-governance" },
            ["codex"] = new[] { "ssg-governance" },
            ["antigravity"] = new[] { "ssg-governance" },
            ["pi"] = new[] { "ssg-governance" },
            ["aider"] = Array.Empty<string>(),
            ["opencode"] = new[] { "ssg-governance" },
            ["replit"] = new[] { "ssg-governance" },
            ["grok-bot"] = new[] { "ssg-governance" },
            ["generic"] = Array.Empty<string>(),
        };

    internal static WizardAgentTogglesCatalog Catalog() => new()
    {
        Hooks = Hooks.ToList(),
        Mcp = Mcp.ToList(),
        HookApplicability = HookApplicability.ToDictionary(p => p.Key, p => p.Value.ToList()),
        McpApplicability = McpApplicability.ToDictionary(p => p.Key, p => p.Value.ToList()),
    };

    internal static string FilePath() => Path.Combine(Paths.SigmashakeHome(), FileName);

    internal static JsonObject Load(string path)
    {
        string text;
        try
        {
            text = File.ReadAllText(path);
        }
        catch (Exception e) when (e is FileNotFoundException or DirectoryNotFoundException)
        {
            return NewDocument();
        }
        catch (Exception e)
        {
            throw new AgentTogglesFileException($"could not read {path}: {e.Message}");
        }

        JsonNode? node;
        try
        {
            node = JsonNode.Parse(text);
        }
        catch (JsonException e)
        {
            throw new AgentTogglesFileException(
                $"{path} is not valid JSON ({e.Message}). Fix the file, or reset to the defaults by deleting it.");
        }

        if (node is not JsonObject root)
        {
            throw new AgentTogglesFileException($"{path} is not a JSON object. Fix the file, or reset to the defaults by deleting it.");
        }

        if (!(root["version"] is JsonValue v && v.TryGetValue<int>(out var version) && version == SchemaVersion))
        {
            throw new AgentTogglesFileException(
                $"{path} has an unknown schema version (expected {SchemaVersion}). Fix the file, or reset to the defaults by deleting it.");
        }

        if (root["agents"] is null)
        {
            root["agents"] = new JsonObject();
        }
        else if (root["agents"] is not JsonObject)
        {
            throw new AgentTogglesFileException($"{path}: \"agents\" is not an object. Fix the file, or reset to the defaults by deleting it.");
        }

        return root;
    }

    private static JsonObject NewDocument() => new() { ["version"] = SchemaVersion, ["agents"] = new JsonObject() };

    internal static void Save(string path, JsonObject document)
    {
        var dir = Path.GetDirectoryName(path)!;
        Directory.CreateDirectory(dir);
        var tmp = Path.Combine(dir, $".agent-toggles-{Guid.NewGuid():N}.json.tmp");
        try
        {
            File.WriteAllText(tmp, document.ToJsonString(new JsonSerializerOptions { WriteIndented = true }));
            File.Move(tmp, path, overwrite: true);
        }
        finally
        {
            try { File.Delete(tmp); } catch { }
        }
    }

    internal static WizardResolvedAgentToggles Resolve(string agentId, JsonObject? saved)
    {
        var resolved = new WizardResolvedAgentToggles();
        var savedHooks = saved?["hooks"] as JsonObject;
        var savedMcp = saved?["mcp"] as JsonObject;

        foreach (var id in HookApplicability.GetValueOrDefault(agentId) ?? Array.Empty<string>())
        {
            resolved.Hooks[id] = savedHooks?[id] is JsonValue v && v.TryGetValue<bool>(out var on) ? on : true;
        }

        foreach (var id in McpApplicability.GetValueOrDefault(agentId) ?? Array.Empty<string>())
        {
            var toggle = new WizardMcpServerToggle { Enabled = true, ToolGroups = new List<string> { DefaultToolGroup } };
            if (savedMcp?[id] is JsonObject entry)
            {
                if (entry["enabled"] is JsonValue e && e.TryGetValue<bool>(out var enabled))
                {
                    toggle.Enabled = enabled;
                }

                if (entry["toolGroups"] is JsonArray groups)
                {
                    toggle.ToolGroups = groups.OfType<JsonValue>()
                        .Select(g => g.TryGetValue<string>(out var s) ? s : null)
                        .OfType<string>()
                        .ToList();
                }
            }

            resolved.Mcp[id] = toggle;
        }

        return resolved;
    }

    internal static object Get(string agentId, string? path = null)
    {
        if (!IsKnownAgent(agentId))
        {
            return new { ok = false, error = UnknownAgentText(agentId) };
        }

        var fallbackUsed = false;
        JsonObject? saved = null;
        try
        {
            saved = Load(path ?? FilePath())["agents"]?[agentId] as JsonObject;
        }
        catch (AgentTogglesFileException e)
        {
            Logging.Log($"getAgentToggles: {e.Message}");
            fallbackUsed = true;
        }

        return new { ok = true, catalog = Catalog(), resolved = Resolve(agentId, saved), fallbackUsed };
    }

    internal static bool IsKnownAgent(string? agentId) => agentId is not null && AgentMeta.Find(agentId) is not null;

    internal static string UnknownAgentText(string? agentId) =>
        $"unknown agent id \"{Truncate(agentId)}\" (known: {string.Join(", ", AgentMeta.All.Select(m => m.Id))})";

    private static string Truncate(string? text) =>
        string.IsNullOrEmpty(text) ? "" : text.Length <= 64 ? text : text[..64];

    internal static string? Validate(string agentId, JsonObject state)
    {
        var hooks = HookApplicability.GetValueOrDefault(agentId) ?? Array.Empty<string>();
        if (state["hooks"] is JsonObject hookMap)
        {
            foreach (var (id, _) in hookMap)
            {
                if (!AllHookIds.Contains(id))
                {
                    return $"unknown hook id \"{Truncate(id)}\"";
                }

                if (!hooks.Contains(id))
                {
                    return $"hook \"{id}\" is not applicable to agent \"{agentId}\"";
                }
            }
        }

        var servers = McpApplicability.GetValueOrDefault(agentId) ?? Array.Empty<string>();
        if (state["mcp"] is JsonObject mcpMap)
        {
            foreach (var (id, entry) in mcpMap)
            {
                var problem = ValidateServer(agentId, id, entry as JsonObject, servers);
                if (problem is not null)
                {
                    return problem;
                }
            }
        }

        return null;
    }

    private static string? ValidateServer(string agentId, string id, JsonObject? entry, string[] applicable)
    {
        var spec = Mcp.FirstOrDefault(m => m.Id == id);
        if (spec is null)
        {
            return $"unknown MCP server id \"{Truncate(id)}\"";
        }

        if (!applicable.Contains(id))
        {
            return $"MCP server \"{id}\" is not applicable to agent \"{agentId}\"";
        }

        if (entry?["toolGroups"] is not JsonArray groups)
        {
            return null;
        }

        var names = groups.Select(g => g is JsonValue v && v.TryGetValue<string>(out var s) ? s : null).ToList();
        foreach (var name in names)
        {
            if (name is null || !spec.ToolGroups.Any(t => t.Id == name))
            {
                return $"unknown tool group \"{Truncate(name)}\" for MCP server \"{id}\"";
            }
        }

        var enabled = !(entry["enabled"] is JsonValue e && e.TryGetValue<bool>(out var on) && !on);
        return enabled && names.Count == 0
            ? $"MCP server \"{id}\" must keep at least one tool group enabled"
            : null;
    }

    internal static (JsonObject? Change, string? Error) ParseChange(JsonElement changes)
    {
        var change = new JsonObject();
        if (changes.ValueKind == JsonValueKind.Undefined || changes.ValueKind == JsonValueKind.Null)
        {
            return (change, null);
        }

        if (changes.ValueKind != JsonValueKind.Object)
        {
            return (null, "invalid changes payload: \"changes\" is not an object");
        }

        if (changes.TryGetProperty("hooks", out var hooks) && hooks.ValueKind != JsonValueKind.Null)
        {
            if (hooks.ValueKind != JsonValueKind.Object)
            {
                return (null, "invalid changes payload: \"hooks\" is not an object");
            }

            var map = new JsonObject();
            foreach (var hook in hooks.EnumerateObject())
            {
                if (hook.Value.ValueKind is not (JsonValueKind.True or JsonValueKind.False))
                {
                    return (null, $"invalid changes payload: hook \"{Truncate(hook.Name)}\" is not a boolean");
                }

                map[hook.Name] = hook.Value.GetBoolean();
            }

            change["hooks"] = map;
        }

        if (changes.TryGetProperty("mcp", out var mcp) && mcp.ValueKind != JsonValueKind.Null)
        {
            if (mcp.ValueKind != JsonValueKind.Object)
            {
                return (null, "invalid changes payload: \"mcp\" is not an object");
            }

            var map = new JsonObject();
            foreach (var server in mcp.EnumerateObject())
            {
                var (entry, error) = ParseServerChange(server);
                if (entry is null)
                {
                    return (null, error);
                }

                map[server.Name] = entry;
            }

            change["mcp"] = map;
        }

        return (change, null);
    }

    private static (JsonObject? Entry, string? Error) ParseServerChange(JsonProperty server)
    {
        if (server.Value.ValueKind != JsonValueKind.Object)
        {
            return (null, $"invalid changes payload: MCP server \"{Truncate(server.Name)}\" is not an object");
        }

        var entry = new JsonObject();
        if (server.Value.TryGetProperty("enabled", out var enabled) && enabled.ValueKind != JsonValueKind.Null)
        {
            if (enabled.ValueKind is not (JsonValueKind.True or JsonValueKind.False))
            {
                return (null, $"invalid changes payload: \"enabled\" of \"{Truncate(server.Name)}\" is not a boolean");
            }

            entry["enabled"] = enabled.GetBoolean();
        }

        if (server.Value.TryGetProperty("toolGroups", out var groups) && groups.ValueKind != JsonValueKind.Null)
        {
            if (groups.ValueKind != JsonValueKind.Array || groups.EnumerateArray().Any(g => g.ValueKind != JsonValueKind.String))
            {
                return (null, $"invalid changes payload: \"toolGroups\" of \"{Truncate(server.Name)}\" is not a list of text");
            }

            var list = new JsonArray();
            foreach (var group in groups.EnumerateArray())
            {
                list.Add(group.GetString());
            }

            entry["toolGroups"] = list;
        }

        return (entry, null);
    }

    internal static JsonObject Merge(JsonObject? existing, JsonObject change)
    {
        var merged = existing is null ? new JsonObject() : (JsonObject)existing.DeepClone();

        if (change["hooks"] is JsonObject hookChange && hookChange.Count > 0)
        {
            var hooks = merged["hooks"] as JsonObject ?? new JsonObject();
            foreach (var (id, value) in hookChange)
            {
                hooks[id] = value?.DeepClone();
            }

            merged["hooks"] = hooks;
        }

        if (change["mcp"] is JsonObject mcpChange && mcpChange.Count > 0)
        {
            var servers = merged["mcp"] as JsonObject ?? new JsonObject();
            foreach (var (id, patch) in mcpChange)
            {
                var entry = servers[id] as JsonObject ?? new JsonObject();
                foreach (var (key, value) in (JsonObject)patch!)
                {
                    entry[key] = value?.DeepClone();
                }

                servers[id] = entry;
            }

            merged["mcp"] = servers;
        }

        return merged;
    }

    internal static object Set(string agentId, JsonElement changes, string? path = null, LockTiming? timing = null)
    {
        if (!IsKnownAgent(agentId))
        {
            return new { ok = false, error = UnknownAgentText(agentId) };
        }

        var (change, parseError) = ParseChange(changes);
        if (change is null)
        {
            return new { ok = false, error = parseError };
        }

        var problem = Validate(agentId, change);
        if (problem is not null)
        {
            return new { ok = false, error = problem };
        }

        var file = path ?? FilePath();
        try
        {
            WithLock(file, timing ?? LockTiming.Default, () =>
            {
                var document = Load(file);
                var agents = (JsonObject)document["agents"]!;
                var merged = Merge(agents[agentId] as JsonObject, change);
                var mergedProblem = Validate(agentId, merged);
                if (mergedProblem is not null)
                {
                    throw new AgentTogglesFileException(mergedProblem);
                }

                agents[agentId] = merged;
                Save(file, document);
            });
        }
        catch (Exception e)
        {
            Logging.Log($"setAgentToggles failed: {e.GetType().Name}: {e.Message}");
            return new { ok = false, error = e.Message.Length <= 4000 ? e.Message : e.Message[..4000] };
        }

        return new { ok = true };
    }

    internal sealed record LockTiming(TimeSpan Retry, TimeSpan Budget, TimeSpan StaleAfter)
    {
        internal static readonly LockTiming Default =
            new(TimeSpan.FromMilliseconds(50), TimeSpan.FromSeconds(2), TimeSpan.FromSeconds(10));
    }

    internal static void WithLock(string path, LockTiming timing, Action work)
    {
        var lockPath = path + ".lock";
        Directory.CreateDirectory(Path.GetDirectoryName(lockPath)!);
        var deadline = DateTime.UtcNow + timing.Budget;
        while (true)
        {
            try
            {
                using (var stream = new FileStream(lockPath, FileMode.CreateNew, FileAccess.Write, FileShare.None))
                using (var writer = new StreamWriter(stream))
                {
                    writer.Write($"pid:{Environment.ProcessId} at:{DateTime.UtcNow:yyyy-MM-dd'T'HH:mm:ss'Z'}\n");
                }

                break;
            }
            catch (Exception e) when (e is IOException or UnauthorizedAccessException)
            {
                if (IsStale(lockPath, timing.StaleAfter))
                {
                    TryDelete(lockPath);
                    continue;
                }

                if (DateTime.UtcNow >= deadline)
                {
                    throw new AgentTogglesFileException(
                        $"could not take the lock {lockPath} in time: another process (the wizard or ssg) is writing {FileName} ({e.Message})");
                }

                Thread.Sleep(timing.Retry);
            }
        }

        try
        {
            work();
        }
        finally
        {
            TryDelete(lockPath);
        }
    }

    internal static bool IsStale(string lockPath, TimeSpan staleAfter)
    {
        try
        {
            var info = new FileInfo(lockPath);
            return info.Exists && DateTime.UtcNow - info.LastWriteTimeUtc > staleAfter;
        }
        catch (Exception e) when (e is IOException or UnauthorizedAccessException)
        {
            return false;
        }
    }

    private static void TryDelete(string path)
    {
        try { File.Delete(path); } catch { }
    }
}

internal sealed class AgentTogglesFileException : Exception
{
    public AgentTogglesFileException(string message) : base(message)
    {
    }
}
