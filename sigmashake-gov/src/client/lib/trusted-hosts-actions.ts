import {httpFailureText} from './allowlist-manager-state';
import {
  parseIpInput,
  ruleIdForIp,
  rulesBlockForIp,
} from './ip-pattern';
import {
  DOMAIN_GATE_ID,
  IP_GATE_ID,
  domainGateBlock,
  ipGateBlock,
  removeGateBlock,
} from './network-policy';

export interface TrustedHostsActionResult {
  ok: boolean;
  message: string;
}

export type FetchLike = (
  input: RequestInfo | URL,
  init?: RequestInit,
) => Promise<Response>;

function stripHeader(content: string): string {
  return content.replace(/^\s*(?:#[^\n]*\n?)*/, '').trim();
}

export const IP_RULE_SCOPE = 'user';

export type RuleScope = 'user' | 'project';

export interface AddIpActionOpts {
  rawInput: string;
  existingDisplays: string[];
  fetchFn: FetchLike;
  headers: Record<string, string>;
}

export async function addIpAction(
  opts: AddIpActionOpts,
): Promise<TrustedHostsActionResult> {
  const {rawInput, existingDisplays, fetchFn, headers} = opts;

  const parsed = parseIpInput(rawInput);
  if (!parsed) {
    return {
      ok: false,
      message:
        'Enter a valid IP address — e.g. 192.168.1.10 or 2001:db8::1',
    };
  }

  const ruleId = ruleIdForIp(parsed);
  if (
    existingDisplays.includes(parsed.display) ||
    existingDisplays.some(
      (_d, _i, _arr) => ruleIdForIp(parseIpInput(_d) ?? parsed) === ruleId,
    )
  ) {
    return {ok: false, message: `${parsed.display} is already allowed`};
  }

  try {
    const res = await fetchFn('/api/rules/upsert-block', {
      method: 'POST',
      headers: {'Content-Type': 'application/json', ...headers},
      body: JSON.stringify({
        file: 'allowed-ips.rules',
        block: rulesBlockForIp(parsed),
        scope: IP_RULE_SCOPE,
      }),
    });
    if (!res.ok) {
      return {
        ok: false,
        message: `Could not add: ${await httpFailureText(res)}`,
      };
    }
    return {ok: true, message: `Allowed ${parsed.display}`};
  } catch (e) {
    return {
      ok: false,
      message: `Could not add: ${e instanceof Error ? e.message : String(e)}`,
    };
  }
}

export interface RevokeIpActionOpts {
  file: string;
  ruleId: string;
  scope: RuleScope;
  fetchFn: FetchLike;
  headers: Record<string, string>;
}

const ID_ONLY_NOT_FOUND = 'HTTP 404: Rule not found';

async function revokeIpRowById(opts: {
  ruleId: string;
  fetchFn: FetchLike;
  headers: Record<string, string>;
}): Promise<TrustedHostsActionResult> {
  const {ruleId, fetchFn, headers} = opts;
  const res = await fetchFn('/api/rules/delete', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-SSG-Human-Confirm': '1',
      ...headers,
    },
    body: JSON.stringify({ruleId}),
  });
  if (res.ok) return {ok: true, message: ''};
  const failure = await httpFailureText(res);
  if (res.status === 404 && failure === ID_ONLY_NOT_FOUND) {
    return {ok: true, message: ''};
  }
  return {ok: false, message: `Could not revoke: ${failure}`};
}

export async function revokeIpAction(
  opts: RevokeIpActionOpts,
): Promise<TrustedHostsActionResult> {
  const {file, ruleId, scope, fetchFn, headers} = opts;
  try {
    const res = await fetchFn('/api/rules/delete', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-SSG-Human-Confirm': '1',
        ...headers,
      },
      body: JSON.stringify({file, ruleId, scope}),
    });
    if (!res.ok) {
      const failure = await httpFailureText(res);
      if (res.status === 404 && failure.includes('Rule not found')) {
        if (scope !== 'user') return {ok: true, message: ''};
        return await revokeIpRowById({ruleId, fetchFn, headers});
      }
      return {ok: false, message: `Could not revoke: ${failure}`};
    }
    return {ok: true, message: ''};
  } catch (e) {
    return {
      ok: false,
      message: `Could not revoke: ${e instanceof Error ? e.message : String(e)}`,
    };
  }
}

export const RULES_LOADED_HEADER = 'X-Rules-Loaded';

export const RULES_NOT_LOADED_HEADER = 'X-Rules-Not-Loaded';

const NOT_LOADED_MESSAGE =
  'the rule did not load (a fleet rule or another rules file owns its id)';

function rulesDidNotLoad(res: Response, gateId: string): boolean {
  if (res.headers.get(RULES_LOADED_HEADER) !== 'partial') return false;
  const list = res.headers.get(RULES_NOT_LOADED_HEADER);
  if (list === null || list.trim() === '') return true;
  return list
    .split(',')
    .map(id => id.trim())
    .includes(gateId);
}

interface SyncAnswer {
  errors: string[];
  warnings: string[];
}

async function readSyncAnswer(res: {
  text?: () => Promise<string>;
}): Promise<SyncAnswer> {
  try {
    const parsed = JSON.parse((await res.text?.()) ?? '') as {
      errors?: unknown;
      warnings?: unknown;
    };
    return {
      errors: Array.isArray(parsed.errors) ? parsed.errors.map(String) : [],
      warnings: Array.isArray(parsed.warnings)
        ? parsed.warnings.map(String)
        : [],
    };
  } catch {
    return {errors: [], warnings: []};
  }
}

export interface ToggleGateActionOpts {
  kind: 'domains' | 'ips';
  currentlyOn: boolean;
  gateFileContent: string;
  fetchFn: FetchLike;
  headers: Record<string, string>;
}

function gateIdFor(kind: 'domains' | 'ips'): string {
  return kind === 'domains' ? DOMAIN_GATE_ID : IP_GATE_ID;
}

async function turnGateOff(opts: ToggleGateActionOpts): Promise<void> {
  const {kind, gateFileContent, fetchFn, headers} = opts;
  const gateId = gateIdFor(kind);
  const res = await fetchFn('/api/rules/delete', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-SSG-Human-Confirm': '1',
      ...headers,
    },
    body: JSON.stringify({file: 'network-gates.rules', ruleId: gateId}),
  });
  if (res.ok) return;
  const body = removeGateBlock(stripHeader(gateFileContent), kind);
  const saveRes = await fetchFn('/api/save-rule', {
    method: 'POST',
    headers: {'Content-Type': 'application/json', ...headers},
    body: JSON.stringify({filename: 'network-gates.rules', content: body}),
  });
  if (!saveRes.ok) throw new Error(await httpFailureText(saveRes));
  if (rulesDidNotLoad(saveRes, gateId)) {
    throw new Error(NOT_LOADED_MESSAGE);
  }
}

function assertGateSynced(answer: SyncAnswer, gateId: string): void {
  const gateReject = answer.errors.find(
    m => m.includes(gateId) || m.includes('network-gates'),
  );
  if (gateReject) {
    throw new Error(`the gate is saved but not active: ${gateReject}`);
  }
  const fleetKept = answer.warnings.find(m =>
    m.includes(`kept fleet rule ${gateId}`),
  );
  if (fleetKept) {
    throw new Error(`the gate is saved but not active: ${fleetKept}`);
  }
}

async function turnGateOn(opts: ToggleGateActionOpts): Promise<void> {
  const {kind, fetchFn, headers} = opts;
  const block = kind === 'domains' ? domainGateBlock() : ipGateBlock();
  const res = await fetchFn('/api/rules/upsert-block', {
    method: 'POST',
    headers: {'Content-Type': 'application/json', ...headers},
    body: JSON.stringify({file: 'network-gates.rules', block}),
  });
  if (!res.ok) throw new Error(await httpFailureText(res));
  if (rulesDidNotLoad(res, gateIdFor(kind))) {
    throw new Error(NOT_LOADED_MESSAGE);
  }
  const sync = await fetchFn('/api/rules/sync-to-db', {
    method: 'POST',
    headers: {'Content-Type': 'application/json', ...headers},
    body: '{}',
  });
  if (!sync.ok) {
    throw new Error(
      `the gate is saved but not active: ${await httpFailureText(sync)}`,
    );
  }
  assertGateSynced(await readSyncAnswer(sync), gateIdFor(kind));
}

export async function toggleGateAction(
  opts: ToggleGateActionOpts,
): Promise<TrustedHostsActionResult> {
  try {
    if (opts.currentlyOn) {
      await turnGateOff(opts);
    } else {
      await turnGateOn(opts);
    }
    return {ok: true, message: ''};
  } catch (e) {
    return {
      ok: false,
      message: `Could not update gate: ${e instanceof Error ? e.message : String(e)}`,
    };
  }
}
