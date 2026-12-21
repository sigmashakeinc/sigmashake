using System.Text.Json;
using System.Text.Json.Nodes;
using Ssfw;

namespace SigmaShake.Desktop.Rpc;

internal sealed class SsfwHost : ISsfwHost
{
    private readonly Func<string, Func<JsonElement, Task<object?>>?> _lookup;

    public SsfwHost(Func<string, Func<JsonElement, Task<object?>>?> lookup) => _lookup = lookup;

    private async Task<T> CallAsync<T>(
        string wire,
        ISsfwValue p,
        Func<JsonElement, T> parse,
        CancellationToken ct,
        Func<JsonElement, JsonElement>? reshape = null,
        Func<JsonElement, JsonElement>? reshapeParams = null)
    {
        var handler = _lookup(wire)
            ?? throw new InvalidOperationException($"no handler is registered for {wire}");
        var args = ToElement(p);
        if (reshapeParams is not null)
        {
            args = reshapeParams(args);
        }
        var raw = await handler(args).WaitAsync(ct);
        var element = JsonSerializer.SerializeToElement(raw, typeof(object), Json.Options);
        return parse(reshape is null ? element : reshape(element));
    }

    private static JsonElement ToElement(ISsfwValue value)
    {
        using var stream = new MemoryStream();
        using (var writer = new Utf8JsonWriter(stream))
        {
            value.Write(writer);
        }
        using var doc = JsonDocument.Parse(stream.ToArray());
        return doc.RootElement.Clone();
    }

    internal static JsonElement WrapStartupStatus(JsonElement legacy)
    {
        var result = new JsonObject();
        if (legacy.ValueKind == JsonValueKind.Object)
        {
            result["hasStatus"] = true;
            result["status"] = JsonNode.Parse(legacy.GetRawText());
        }
        else
        {
            result["hasStatus"] = false;
        }
        return JsonSerializer.SerializeToElement(result);
    }

    internal static JsonElement ReshapeAgentToggles(JsonElement legacy)
    {
        if (JsonNode.Parse(legacy.GetRawText()) is not JsonObject root)
        {
            return legacy;
        }
        if (root["catalog"] is JsonObject catalog)
        {
            catalog["hookApplicability"] = ToPairs(catalog["hookApplicability"], "agentId", "ids");
            catalog["mcpApplicability"] = ToPairs(catalog["mcpApplicability"], "agentId", "ids");
        }
        if (root["resolved"] is JsonObject resolved)
        {
            resolved["hooks"] = ToPairs(resolved["hooks"], "id", "enabled");
            resolved["mcp"] = ToMerged(resolved["mcp"], "id");
        }
        return JsonSerializer.SerializeToElement(root);
    }

    internal static JsonElement ReshapeAgentTogglesParams(JsonElement contract)
    {
        if (JsonNode.Parse(contract.GetRawText()) is not JsonObject root || root["changes"] is not JsonObject changes)
        {
            return contract;
        }

        if (changes["hooks"] is JsonArray hooks)
        {
            var map = new JsonObject();
            foreach (var item in hooks.OfType<JsonObject>())
            {
                if (item["id"] is JsonValue id && id.TryGetValue<string>(out var key))
                {
                    map[key] = item["enabled"]?.DeepClone();
                }
            }

            changes["hooks"] = map;
        }

        if (changes["mcp"] is JsonArray servers)
        {
            var map = new JsonObject();
            foreach (var item in servers.OfType<JsonObject>())
            {
                if (item["id"] is JsonValue id && id.TryGetValue<string>(out var key))
                {
                    var entry = new JsonObject();
                    foreach (var field in item.Where(f => f.Key != "id"))
                    {
                        entry[field.Key] = field.Value?.DeepClone();
                    }

                    map[key] = entry;
                }
            }

            changes["mcp"] = map;
        }

        return JsonSerializer.SerializeToElement(root);
    }

    private static JsonArray ToPairs(JsonNode? map, string keyName, string valueName)
    {
        var list = new JsonArray();
        if (map is JsonObject obj)
        {
            foreach (var pair in obj.OrderBy(x => x.Key, StringComparer.Ordinal))
            {
                list.Add(new JsonObject
                {
                    [keyName] = pair.Key,
                    [valueName] = pair.Value?.DeepClone(),
                });
            }
        }
        return list;
    }

    private static JsonArray ToMerged(JsonNode? map, string keyName)
    {
        var list = new JsonArray();
        if (map is JsonObject obj)
        {
            foreach (var pair in obj.OrderBy(x => x.Key, StringComparer.Ordinal))
            {
                var item = new JsonObject { [keyName] = pair.Key };
                if (pair.Value is JsonObject fields)
                {
                    foreach (var field in fields)
                    {
                        item[field.Key] = field.Value?.DeepClone();
                    }
                }
                list.Add(item);
            }
        }
        return list;
    }

    public Task<FinishWizardResult> FinishWizardAsync(FinishWizardParams p, CancellationToken ct) =>
        CallAsync("finishWizard", p, FinishWizardResult.FromJson, ct);

    public Task<FinishWizardToPathResult> FinishWizardToPathAsync(FinishWizardToPathParams p, CancellationToken ct) =>
        CallAsync("finishWizardToPath", p, FinishWizardToPathResult.FromJson, ct);

    public Task<GetAgentTogglesResult> GetAgentTogglesAsync(GetAgentTogglesParams p, CancellationToken ct) =>
        CallAsync("getAgentToggles", p, GetAgentTogglesResult.FromJson, ct, ReshapeAgentToggles);

    public Task<GetAppInfoResult> GetAppInfoAsync(GetAppInfoParams p, CancellationToken ct) =>
        CallAsync("getAppInfo", p, GetAppInfoResult.FromJson, ct);

    public Task<GetDefaultProjectDirResult> GetDefaultProjectDirAsync(GetDefaultProjectDirParams p, CancellationToken ct) =>
        CallAsync("getDefaultProjectDir", p, GetDefaultProjectDirResult.FromJson, ct);

    public Task<GetHostLaneResult> GetHostLaneAsync(GetHostLaneParams p, CancellationToken ct) =>
        CallAsync("getHostLane", p, GetHostLaneResult.FromJson, ct);

    public Task<GetInitPlanResult> GetInitPlanAsync(GetInitPlanParams p, CancellationToken ct) =>
        CallAsync("getInitPlan", p, GetInitPlanResult.FromJson, ct);

    public Task<GetStartupStatusResult> GetStartupStatusAsync(GetStartupStatusParams p, CancellationToken ct) =>
        CallAsync("getStartupStatus", p, GetStartupStatusResult.FromJson, ct, WrapStartupStatus);

    public Task<GetWizardStateResult> GetWizardStateAsync(GetWizardStateParams p, CancellationToken ct) =>
        CallAsync("getWizardState", p, GetWizardStateResult.FromJson, ct);

    public Task<ListAgentsResult> ListAgentsAsync(ListAgentsParams p, CancellationToken ct) =>
        CallAsync("listAgents", p, ListAgentsResult.FromJson, ct);

    public Task<ListHubRulesetsResult> ListHubRulesetsAsync(ListHubRulesetsParams p, CancellationToken ct) =>
        CallAsync("listHubRulesets", p, ListHubRulesetsResult.FromJson, ct);

    public Task<MarkCompleteResult> MarkCompleteAsync(MarkCompleteParams p, CancellationToken ct) =>
        CallAsync("markComplete", p, MarkCompleteResult.FromJson, ct);

    public Task<OpenStartupLogResult> OpenStartupLogAsync(OpenStartupLogParams p, CancellationToken ct) =>
        CallAsync("openStartupLog", p, OpenStartupLogResult.FromJson, ct);

    public Task<PickDirectoryResult> PickDirectoryAsync(PickDirectoryParams p, CancellationToken ct) =>
        CallAsync("pickDirectory", p, PickDirectoryResult.FromJson, ct);

    public Task<RetryStartupResult> RetryStartupAsync(RetryStartupParams p, CancellationToken ct) =>
        CallAsync("retryStartup", p, RetryStartupResult.FromJson, ct);

    public Task<Ssfw.RunInstallResult> RunInstallAsync(RunInstallParams p, CancellationToken ct) =>
        CallAsync("runInstall", p, Ssfw.RunInstallResult.FromJson, ct);

    public Task<SetAgentResult> SetAgentAsync(SetAgentParams p, CancellationToken ct) =>
        CallAsync("setAgent", p, SetAgentResult.FromJson, ct);

    public Task<SetAgentTogglesResult> SetAgentTogglesAsync(SetAgentTogglesParams p, CancellationToken ct) =>
        CallAsync("setAgentToggles", p, SetAgentTogglesResult.FromJson, ct, reshapeParams: ReshapeAgentTogglesParams);

    public Task<SetWindowOpacityResult> SetWindowOpacityAsync(SetWindowOpacityParams p, CancellationToken ct) =>
        CallAsync("setWindowOpacity", p, SetWindowOpacityResult.FromJson, ct);

    public Task<DesktopHostInfoResult> DesktopHostInfoAsync(DesktopHostInfoParams p, CancellationToken ct) =>
        CallAsync("desktopHostInfo", p, DesktopHostInfoResult.FromJson, ct);

    public Task<GetPendingNavigationResult> GetPendingNavigationAsync(GetPendingNavigationParams p, CancellationToken ct) =>
        CallAsync("getPendingNavigation", p, GetPendingNavigationResult.FromJson, ct);

    public Task<SaveBlobDownloadResult> SaveBlobDownloadAsync(SaveBlobDownloadParams p, CancellationToken ct) =>
        CallAsync("saveBlobDownload", p, SaveBlobDownloadResult.FromJson, ct);

    public Task<SetTermsAcceptedResult> SetTermsAcceptedAsync(SetTermsAcceptedParams p, CancellationToken ct) =>
        CallAsync("setTermsAccepted", p, SetTermsAcceptedResult.FromJson, ct);

    public Task<SetProfileResult> SetProfileAsync(SetProfileParams p, CancellationToken ct) =>
        CallAsync("setProfile", p, SetProfileResult.FromJson, ct);

    public Task<SkipAgentResult> SkipAgentAsync(SkipAgentParams p, CancellationToken ct) =>
        CallAsync("skipAgent", p, SkipAgentResult.FromJson, ct);
}
