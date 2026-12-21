import {fmtBucket, fmtZ} from '../components/anomalies/anomalyModel';
import {type Band, effectiveStd, type ScoredPoint, Z_BANDS} from './anomaly';

export type ConcernLevel = 'watch' | 'look' | 'act';

export interface FindingExplanation {
  state: 'flagged' | 'learning';
  level: ConcernLevel | null;
  levelLabel: string;
  headline: string;
  why: string;
  meaning: {benign: string[]; concerning: string[]};
  checks: string[];
  related: string[];
  window: {startMs: number; endMs: number};
  drill: {kind: 'audit'; params: Record<string, string>} | {kind: 'page'; href: string} | null;
}

type Drill = FindingExplanation['drill'];
type TimeWindow = FindingExplanation['window'];
type Adjust = 0 | -1;

const WARMUP_SAMPLES = 12;

const LEVELS = ['watch', 'look', 'act'] as const;
const LEVEL_LABEL: Record<ConcernLevel, string> = {
  watch: 'Watch',
  look: 'Look into it',
  act: 'Act now',
};
const DEGREE: Record<1 | 2 | 3, string> = {1: 'a little', 2: 'clearly', 3: 'far'};
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

interface Side {
  adjust: Adjust;
  benign: string[];
  concerning: string[];
  checks: string[];
}

interface Signal {
  what: string;
  count: boolean;
  holdAtZero?: boolean;
  up: Side;
  down: Side;
}

const ALLOW: Signal = {
  what: 'allowed tool calls',
  count: true,
  up: {
    adjust: -1,
    benign: [
      'Possibly an agent is doing more routine work than usual.',
      'Possibly a new workflow or a bigger batch of tasks started.',
    ],
    concerning: [
      'Possibly a rule was loosened, so calls that were blocked before now pass.',
      'Possibly an agent is making many calls in a short time with no person watching.',
    ],
    checks: [
      'Open the events in this window and check which tools were allowed.',
      'Check if a rule was changed or removed before the rise.',
      'Check which agent or client made the calls.',
    ],
  },
  down: {
    adjust: 0,
    benign: [
      'Possibly the agents are idle, or the work for this period is done.',
      'Possibly people are using the tools less in this window.',
    ],
    concerning: [
      'Possibly a rule now blocks work that used to pass.',
      'Possibly a client or agent stopped sending calls because of an error.',
    ],
    checks: [
      'Open the events in this window and compare them with the same time before.',
      'Check if a new or changed rule now blocks normal calls.',
      'Check that each client is still connected.',
    ],
  },
};

const ASK: Signal = {
  what: 'tool calls sent for approval',
  count: true,
  holdAtZero: true,
  up: {
    adjust: 0,
    benign: [
      'Possibly a new kind of task needs approval by design.',
      'Possibly a team started a project that touches more tools.',
    ],
    concerning: [
      'Possibly an agent keeps trying actions that the rules send for approval.',
      'Possibly a rule now asks about many calls it did not ask about before.',
    ],
    checks: [
      'Open the Approvals page and see what is waiting.',
      'Check which rule sent the most calls for approval.',
      'Check which agent or client sent the requests.',
    ],
  },
  down: {
    adjust: -1,
    benign: [
      'Possibly agents are doing less work that needs approval.',
      'Possibly a rule that used to ask now allows or blocks the call.',
    ],
    concerning: [
      'Possibly a rule stopped asking, so calls that needed review now pass without a person.',
      'Possibly requests that needed approval are not reaching the Approvals page.',
    ],
    checks: [
      'Check if a rule was changed so that it no longer asks.',
      'Open the events in this window and check the decisions.',
      'Check the Approvals page for requests that are stuck.',
    ],
  },
};

const BLOCK: Signal = {
  what: 'blocked tool calls',
  count: true,
  holdAtZero: true,
  up: {
    adjust: 0,
    benign: [
      'Possibly an agent keeps retrying an action that a rule blocks by design.',
      'Possibly a rule is too broad and blocks normal work.',
    ],
    concerning: [
      'Possibly an agent is trying an action it should not do.',
      'Possibly someone is trying to get around a rule.',
    ],
    checks: [
      'Open the events in this window and see which rule blocked each call.',
      'Check if a new rule or a rule update came before the rise.',
      'Check which agent or client made the blocked calls.',
    ],
  },
  down: {
    adjust: -1,
    benign: [
      'Possibly agents made fewer risky calls in this window.',
      'Possibly the work in this window was simpler.',
    ],
    concerning: [
      'Possibly a rule that blocked calls before stopped matching after an update.',
      'Possibly a client now sends calls on a path that the rules do not see.',
    ],
    checks: [
      'Check if a rule was changed or removed before the drop.',
      'Check that each client is still connected to the ssg service.',
      'Compare the block count with the same time last week.',
    ],
  },
};

const FORCE: Signal = {
  what: 'tool calls replaced by a rule action',
  count: true,
  holdAtZero: true,
  up: {
    adjust: 0,
    benign: [
      'Possibly a rule that swaps a command for another form now matches more often.',
      'Possibly a new rule was added for a known kind of call.',
    ],
    concerning: [
      'Possibly a rule keeps replacing calls that the agent insists on making.',
      'Possibly an agent is trying actions that rules keep rewriting.',
    ],
    checks: [
      'Open the events in this window and find the calls that were replaced.',
      'Check if a new rule or a rule update came before the rise.',
      'Check which agent or client made the calls.',
    ],
  },
  down: {
    adjust: -1,
    benign: [
      'Possibly agents made fewer calls that rules rewrite.',
      'Possibly the work in this window did not need rewrites.',
    ],
    concerning: [
      'Possibly a rule that rewrote calls before stopped matching after an update.',
      'Possibly a client now sends calls on a path that the rules do not see.',
    ],
    checks: [
      'Check if a rule was changed or removed before the drop.',
      'Check that each client is still connected to the ssg service.',
      'Compare the count with the same time last week.',
    ],
  },
};

const VERDICT: Signal = {
  what: 'risk score from STRIKE, the agent runtime monitor',
  count: false,
  up: {
    adjust: 0,
    benign: [
      'Possibly a new tool or plugin was added, and its calls score higher for now.',
      'Possibly a kind of work that is expected in this setup scored higher.',
    ],
    concerning: [
      'Possibly recent calls match patterns that STRIKE links with risk.',
      'Possibly the agent setup has a new path that STRIKE rates as risky.',
    ],
    checks: [
      'Open the STRIKE page and read the latest verdicts.',
      'Check which band the recent verdicts fall into.',
      'Check what changed in the setup before the rise, such as a new tool or rule.',
    ],
  },
  down: {
    adjust: -1,
    benign: [
      'Possibly a risky tool was removed or turned off.',
      'Possibly the work in this window was low risk.',
    ],
    concerning: [
      'Possibly STRIKE sees fewer calls, so its score rests on less data.',
      'Possibly the feed from the ssg log is down or has gaps.',
    ],
    checks: [
      'Open the STRIKE page and check the feed status.',
      'Check the governance log on the Anomalies page for gaps.',
      'Check that the ssg service is running.',
    ],
  },
};

const LOOKUPS: Signal = {
  what: 'domain lookups',
  count: true,
  holdAtZero: true,
  up: {
    adjust: 0,
    benign: [
      'Possibly a new tool or project started and reads more sites.',
      'Possibly agents reach a new site for a task, such as package documentation.',
    ],
    concerning: [
      'Possibly an agent is checking many domains, which can mean data is being sent out.',
      'Possibly an agent visits unknown domains that are not on the trusted list.',
    ],
    checks: [
      'Check the trusted hosts list on the network route for domains that are new.',
      'Check which agent or client made the lookups.',
      'Compare the count with the same time last week.',
    ],
  },
  down: {
    adjust: -1,
    benign: [
      'Possibly agents used fewer new sites in this window.',
      'Possibly the work in this window used sites that were already known.',
    ],
    concerning: [
      'Possibly the domain check stopped running, so lookups are not counted.',
      'Possibly agents reach domains on a path that does not use the domain check.',
    ],
    checks: [
      'Check that the domain check service is running.',
      'Check the trusted hosts list on the network route for recent domain rules.',
      'Compare the count with the same time last week.',
    ],
  },
};

const HUMAN_DOMAIN: Signal = {
  what: 'human decisions on domains',
  count: true,
  up: {
    adjust: 0,
    benign: [
      'Possibly a review of new domains is in progress.',
      'Possibly a person is clearing a backlog of domain requests.',
    ],
    concerning: [
      'Possibly many new domains were asked about in a short time, which can mean an agent reaches many sites.',
      'Possibly domains are approved quickly with no check of each one.',
    ],
    checks: [
      'Open the Approvals page and see which domains were decided.',
      'Check who made the decisions.',
      'Check the trusted hosts list on the network route for domains that were added.',
    ],
  },
  down: {
    adjust: -1,
    benign: [
      'Possibly no new domains needed a review in this window.',
      'Possibly the reviewer was away for this period.',
    ],
    concerning: [
      'Possibly new domain requests are waiting and not reviewed.',
      'Possibly the request path to the Approvals page is broken.',
    ],
    checks: [
      'Open the Approvals page and check for waiting domain requests.',
      'Check that the domain check service is running.',
      'Compare the count with the same time last week.',
    ],
  },
};

const LOOKUP_ERRORS: Signal = {
  what: 'domain lookup errors',
  count: true,
  holdAtZero: true,
  up: {
    adjust: 0,
    benign: [
      'Possibly a site was down or slow for a while.',
      'Possibly agents tried domains that do not exist.',
    ],
    concerning: [
      'Possibly the domain check service is not healthy.',
      'Possibly an agent is trying many domains that fail, which can be scanning.',
    ],
    checks: [
      'Check that the domain check service is running.',
      'Check if the errors come from one domain or from many.',
      'Open the events in this window and find the agent that made the lookups.',
    ],
  },
  down: {
    adjust: -1,
    benign: ['Possibly a site or service recovered.', 'Possibly fewer unknown domains were tried.'],
    concerning: [
      'Possibly errors are no longer counted because the service stopped reporting.',
      'Possibly agents now fail in a way that the counter does not see.',
    ],
    checks: [
      'Check that the domain check service is running.',
      'Check the lane for a flat line that means no data.',
      'Compare the count with the same time last week.',
    ],
  },
};

const OUTBOUND: Signal = {
  what: 'outbound network requests',
  count: true,
  up: {
    adjust: 0,
    benign: [
      'Possibly a tool downloads packages or updates.',
      'Possibly an agent is doing normal web work.',
    ],
    concerning: [
      'Possibly data is being sent to an outside service in large amounts.',
      'Possibly an agent is sending requests in a loop.',
    ],
    checks: [
      'Check which hosts received the requests.',
      'Check which agent or process made the requests.',
      'Check if a new tool or update started at the same time.',
    ],
  },
  down: {
    adjust: 0,
    benign: ['Possibly less network work ran in this window.', 'Possibly the agents were idle.'],
    concerning: [
      'Possibly the outbound proxy (the server that relays outside requests) stopped, so traffic goes around it.',
      'Possibly tools now send traffic on a path that the proxy does not see.',
    ],
    checks: [
      'Check that the outbound proxy (the server that relays outside requests) is running.',
      'Check the proxy setting of the agent tools.',
      'Compare the count with the same time last week.',
    ],
  },
};

const OUTBOUND_BLOCKED: Signal = {
  what: 'blocked outbound requests',
  count: true,
  up: {
    adjust: 0,
    benign: [
      'Possibly a tool tried a host that is not on the allow list (the hosts that outbound requests may reach) by mistake.',
      'Possibly the allow list is not complete yet for a new tool.',
    ],
    concerning: [
      'Possibly an agent or process tries to send data to an unknown host.',
      'Possibly a process repeats a blocked request in a loop.',
    ],
    checks: [
      'Check which hosts were blocked.',
      'Check which process made the requests.',
      'Check if the allow list (the hosts that outbound requests may reach) changed before the rise.',
    ],
  },
  down: {
    adjust: -1,
    benign: [
      'Possibly tools now use hosts that are allowed.',
      'Possibly fewer attempts were made to unknown hosts.',
    ],
    concerning: [
      'Possibly a change to the allow list (the hosts that outbound requests may reach) lets requests pass that were blocked before.',
      'Possibly requests now avoid the outbound proxy (the server that relays outside requests).',
    ],
    checks: [
      'Check if the allow list (the hosts that outbound requests may reach) changed before the drop.',
      'Check that the agent tools use the outbound proxy (the server that relays outside requests).',
      'Compare the count with the same time last week.',
    ],
  },
};

const OUTBOUND_ASKED: Signal = {
  what: 'outbound requests sent for approval',
  count: true,
  up: {
    adjust: 0,
    benign: [
      'Possibly a new tool started and needs its hosts approved once.',
      'Possibly a team approved a new service on purpose.',
    ],
    concerning: [
      'Possibly a process keeps asking for hosts that nobody approves.',
      'Possibly an agent is trying hosts that it should not reach.',
    ],
    checks: [
      'Open the Approvals page and see which requests are waiting.',
      'Check which hosts were asked about.',
      'Check which process made the requests.',
    ],
  },
  down: {
    adjust: -1,
    benign: [
      'Possibly tools use hosts that are already approved.',
      'Possibly less new work ran in this window.',
    ],
    concerning: [
      'Possibly a rule now allows requests that used to wait for approval.',
      'Possibly requests now avoid the outbound proxy (the server that relays outside requests).',
    ],
    checks: [
      'Check if the allow list (the hosts that outbound requests may reach) changed before the drop.',
      'Open the Approvals page and check for stuck requests.',
      'Check that the outbound proxy (the server that relays outside requests) is running.',
    ],
  },
};

const FIXED = new Map<string, Signal>([
  ['ssg:decision=allow', ALLOW],
  ['ssg:decision=ask', ASK],
  ['ssg:decision=block', BLOCK],
  ['ssg:decision=force', FORCE],
  ['verdict-score', VERDICT],
  ['network-domain:analyze', LOOKUPS],
  ['network-domain:human', HUMAN_DOMAIN],
  ['network-domain:errors', LOOKUP_ERRORS],
  ['egress:total', OUTBOUND],
  ['egress:blocked', OUTBOUND_BLOCKED],
  ['egress:asked', OUTBOUND_ASKED],
]);

function tailOf(key: string, prefix: string): string | null {
  if (!key.startsWith(prefix)) return null;
  const tail = key.slice(prefix.length);
  return tail === '' ? null : tail;
}

function ruleSignal(id: string): Signal {
  return {
    what: `calls that rule ${id} blocked or sent for approval`,
    count: true,
    up: {
      adjust: 0,
      benign: [
        'Possibly a new kind of call came in, and the rule matched it as designed.',
        "Possibly the rule's matching area grew after an update.",
      ],
      concerning: [
        'Possibly an agent keeps hitting the same rule, which can mean it tries a blocked action.',
        'Possibly the rule is too broad and catches normal calls.',
      ],
      checks: [
        'Open the events in this window and find the calls this rule matched.',
        'Check if the rule changed before the rise.',
        'Check which agent or client triggered the rule.',
      ],
    },
    down: {
      adjust: 0,
      benign: [
        'Possibly fewer calls match this rule now, which is expected.',
        'Possibly the work that the rule covers is less common now.',
      ],
      concerning: [
        "Possibly an update broke the rule's pattern, so it no longer matches.",
        'Possibly calls now reach the system on a path that this rule does not cover.',
      ],
      checks: [
        'Check if the rule was changed before the drop.',
        'Test the rule with a sample call and confirm it still matches.',
        'Check which clients still send the calls that this rule covers.',
      ],
    },
  };
}

function clientSignal(name: string): Signal {
  return {
    what: `tool calls from client ${name}`,
    count: true,
    up: {
      adjust: 0,
      benign: [
        "Possibly the client's user started a bigger task.",
        'Possibly the client was updated and now makes extra checks.',
      ],
      concerning: [
        'Possibly an agent is in a loop and repeats calls.',
        'Possibly the client makes calls that no person started.',
      ],
      checks: [
        'Open the events in this window for this client.',
        'Check what task the client was running at that time.',
        'Check if the client was updated or its settings changed before the rise.',
      ],
    },
    down: {
      adjust: 0,
      benign: [
        'Possibly the client is not in use at this time.',
        'Possibly the user stopped the task.',
      ],
      concerning: [
        'Possibly the client hook (the small program that sends each call to ssg) or its connection broke, so its calls do not reach the ssg service.',
        'Possibly the client was removed or changed and it no longer sends calls.',
      ],
      checks: [
        'Check that the client is still installed and connected.',
        'Start a test call from the client and check that it appears in the events.',
        'Check that the ssg service is running.',
      ],
    },
  };
}

function genericSignal(label: string): Signal {
  const side: Side = {
    adjust: 0,
    benign: [
      'It could be that activity in this window was different from usual.',
      'Possibly a change in the setup or the workload explains it.',
    ],
    concerning: [
      'Possibly something changed in the system that this page does not name.',
      'Possibly an unexpected source is making this change.',
    ],
    checks: [
      'Check what changed in the setup around this time.',
      'Open the events in this window and find the source of the change.',
      'Ask the team that owns this item if you are not sure what it counts.',
    ],
  };
  return {what: `readings of "${label}"`, count: false, up: side, down: side};
}

function signalFor(key: string, label: string): Signal {
  const fixed = FIXED.get(key);
  if (fixed !== undefined) return fixed;
  const rule = tailOf(key, 'ssg:rule=');
  if (rule !== null) return ruleSignal(rule);
  const client = tailOf(key, 'ssg:client=');
  if (client !== null) return clientSignal(client);
  return genericSignal(label);
}

function windowOf(t: number, bucketS: number): TimeWindow {
  const hasBucket = Number.isFinite(bucketS) && bucketS > 0;
  return {startMs: t, endMs: hasBucket ? t + bucketS * 1000 : t};
}

function clock(ms: number): string {
  const d = new Date(ms);
  if (Number.isNaN(d.getTime())) return 'unknown time';
  const pad = (n: number): string => String(n).padStart(2, '0');
  return `${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function dateClock(ms: number): string {
  const d = new Date(ms);
  if (Number.isNaN(d.getTime())) return 'unknown time';
  return `${d.getDate()} ${MONTHS[d.getMonth()]} ${clock(ms)}`;
}

function sameDay(a: number, b: number): boolean {
  const da = new Date(a);
  const db = new Date(b);
  return (
    da.getFullYear() === db.getFullYear() &&
    da.getMonth() === db.getMonth() &&
    da.getDate() === db.getDate()
  );
}

function numberText(v: number, count: boolean): string {
  return count ? String(Math.round(v)) : String(Number(v.toFixed(2)));
}

function levelOf(band: Band, adjust: Adjust): ConcernLevel {
  const n = Math.min(LEVELS.length, Math.max(1, band + adjust));
  return LEVELS[n - 1];
}

function wordOf(diff: number): string {
  if (diff > 0) return 'above normal';
  if (diff < 0) return 'below normal';
  return 'at the average';
}

function windowPhrase(bucketS: number, win: TimeWindow): string {
  if (!(Number.isFinite(bucketS) && bucketS > 0)) return `at ${clock(win.startMs)}`;
  const fmt = sameDay(win.startMs, win.endMs) ? clock : dateClock;
  return `in the ${fmtBucket(bucketS)} window from ${fmt(win.startMs)} to ${fmt(win.endMs)}`;
}

function capitalize(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1);
}

function drillFor(source: string, key: string, win: TimeWindow): Drill {
  if (source === 'strike') return {kind: 'page', href: '/strike'};
  if (source !== 'ssg') return null;
  const range = {since: String(win.startMs), until: String(win.endMs)};
  const decision = tailOf(key, 'ssg:decision=');
  if (decision !== null) return {kind: 'audit', params: {...range, decision}};
  const rule = tailOf(key, 'ssg:rule=');
  if (rule !== null) return {kind: 'audit', params: {...range, rule}};
  const client = tailOf(key, 'ssg:client=');
  if (client !== null) return {kind: 'audit', params: {...range, client}};
  return {kind: 'audit', params: range};
}

function relatedLabels(
  key: string,
  related: ReadonlyArray<{key: string; label: string; point: ScoredPoint}>
): string[] {
  return related.filter(r => r.key !== key && r.point.band >= 1).map(r => r.label);
}

function learningOf(
  sig: Signal,
  value: number | null,
  win: TimeWindow,
  drill: Drill
): FindingExplanation {
  const valueNote =
    value === null ? '' : ` The value in this window is ${numberText(value, sig.count)}.`;
  return {
    state: 'learning',
    level: null,
    levelLabel: 'Still learning',
    headline: `Still learning what is normal for ${sig.what}.`,
    why: `There is not enough history yet to know what is normal. This line needs ${WARMUP_SAMPLES} samples first.${valueNote}`,
    meaning: {benign: [], concerning: []},
    checks: ['Check this item again after more history has built up.'],
    related: [],
    window: win,
    drill,
  };
}

function flaggedOf(
  sig: Signal,
  band: Band,
  value: number,
  mean: number,
  std: number,
  z: number,
  bucketS: number,
  win: TimeWindow
): Omit<FindingExplanation, 'related' | 'drill'> {
  const diff = value - mean;
  const side = sig[diff < 0 ? 'down' : 'up'];
  const adjust: Adjust = sig.holdAtZero === true && diff < 0 && value === 0 ? 0 : side.adjust;
  const level = levelOf(band, adjust);
  const word = wordOf(diff);
  const sd = effectiveStd(mean, std);
  const k = Z_BANDS[0];
  const low = sig.count ? Math.max(0, mean - k * sd) : mean - k * sd;
  const high = mean + k * sd;
  const headline =
    band === 0
      ? `${capitalize(sig.what)}: within the usual range.`
      : `${capitalize(sig.what)}: ${DEGREE[band]} ${word}.`;
  const why =
    `${numberText(value, sig.count)} ${sig.what} ${windowPhrase(bucketS, win)}. ` +
    `Normal is about ${numberText(low, sig.count)} to ${numberText(high, sig.count)} ` +
    `(average ${numberText(mean, sig.count)}). ` +
    `That is ${fmtZ(Math.abs(z))} times the usual variation, ${word}.`;
  return {
    state: 'flagged',
    level,
    levelLabel: LEVEL_LABEL[level],
    headline,
    why,
    meaning: {benign: side.benign, concerning: side.concerning},
    checks: side.checks,
    window: win,
  };
}

export function explainFinding(input: {
  source: string;
  seriesKey: string;
  seriesLabel: string;
  point: ScoredPoint;
  bucketS: number;
  related?: Array<{key: string; label: string; point: ScoredPoint}>;
}): FindingExplanation {
  const {source, seriesKey, seriesLabel, point, bucketS} = input;
  const win = windowOf(point.t, bucketS);
  const sig = signalFor(seriesKey, seriesLabel);
  const drill = drillFor(source, seriesKey, win);
  const related = relatedLabels(seriesKey, input.related ?? []);
  const {value, mean, std, z} = point;
  if (z === null || value === null || mean === null || std === null) {
    return {...learningOf(sig, value, win, drill), related};
  }
  return {...flaggedOf(sig, point.band, value, mean, std, z, bucketS, win), related, drill};
}
