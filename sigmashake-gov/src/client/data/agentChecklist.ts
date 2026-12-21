export type GuardKind = 'block' | 'ask' | 'lockdown';

export interface ChecklistCategory {
  id: string;
  name: string;
  emoji: string;
  blurb: string;
}

export interface ChecklistItem {
  id: string;
  categoryId: string;
  emoji: string;
  title: string;
  whyItMatters: string;
  plainDescription: string;
  example: string;
  tryThis: string;
  presetIds: string[];
  recommended: boolean;
  kind: GuardKind;
}

export interface TodoItem {
  emoji: string;
  label: string;
  sub: string;
}

export interface ChecklistProfile {
  id: string;
  name: string;
  emoji: string;
  tagline: string;
  whoFor: string;
  presetIds: string[];
  recommended?: boolean;
}

export const CHECKLIST_CATEGORIES: ChecklistCategory[] = [
  {
    id: 'files-and-code',
    name: 'Files & Code',
    emoji: '📁',
    blurb:
      'Your AI reads and writes your code freely — these only step in when something irreversible is about to happen.',
  },
  {
    id: 'secrets',
    name: 'Secrets & Credentials',
    emoji: '🔑',
    blurb:
      'API keys, .env files, SSH keys — the stuff that gets you hacked or billed the moment it leaks.',
  },
  {
    id: 'money',
    name: 'Money & Spend',
    emoji: '💳',
    blurb:
      'Anything that touches a billing meter — paid APIs, cloud compute. One runaway loop should never cause a surprise bill.',
  },
  {
    id: 'data',
    name: 'Databases & Data',
    emoji: '🗄️',
    blurb:
      'Your database should never get wiped during a coding session. A speed bump in front of destructive data commands.',
  },
  {
    id: 'deploys',
    name: 'Deploys & Infrastructure',
    emoji: '🚀',
    blurb:
      'Shipping to prod with the wrong flags turns a five-minute task into a five-hour incident.',
  },
  {
    id: 'network-comms',
    name: 'Network & Communications',
    emoji: '🌐',
    blurb:
      'Outbound requests, emails, and messages. If your AI can reach the internet, it can ping the wrong endpoint — or the wrong person.',
  },
  {
    id: 'packages',
    name: 'Package Installs',
    emoji: '📦',
    blurb:
      'Every new dependency is a supply-chain decision. Your AI should ask before adding packages you haven’t reviewed.',
  },
];

export const CHECKLIST_ITEMS: ChecklistItem[] = [
  {
    id: 'no-erase-files',
    categoryId: 'files-and-code',
    emoji: '🗑️',
    title: 'Never wipe my files — or my way to recover them',
    whyItMatters:
      'One wrong delete-everything command wipes a whole folder tree instantly — and if it also destroys your backups and snapshots, there is no undo at all.',
    plainDescription:
      'Blocks the commands whose only job is destruction: delete-everything commands, disk-wipe tools, and bulk find-and-delete. It also guards your safety net — your AI can’t delete the snapshots, shadow copies, or restore points you’d use to roll back, can’t overwrite a whole hard drive, and can’t pull the ransomware move of scrambling your files and shredding the originals in one step. Making a backup or taking a new snapshot is always fine — only destroying your recovery points is blocked.',
    example:
      'Your AI tries to “free up space” by deleting all your disk snapshots — the exact undo you’d need if something went wrong. Blocked, so your safety net stays intact.',
    tryThis:
      'Ask your AI to delete your filesystem snapshots (or to recursively delete a throwaway folder). You’ll see a DENY — never — while “create a new snapshot” still works.',
    presetIds: ['no-destructive-fs'],
    recommended: true,
    kind: 'block',
  },
  {
    id: 'ask-before-config',
    categoryId: 'files-and-code',
    emoji: '🛡️',
    title: 'Check with me before touching key project files',
    whyItMatters:
      'A wrong edit to package.json or your CI config can silently break builds for your whole team.',
    plainDescription:
      'Pauses and asks before your AI overwrites manifests, lockfiles, shell startup files, git config, CI pipelines, or AI instruction files like CLAUDE.md.',
    example:
      'Your AI updates your GitHub Actions workflow — then every push in the repo starts failing. You get to review it first instead.',
    tryThis:
      'Ask your AI to add a dependency to package.json. It pauses and asks for your OK before saving.',
    presetIds: ['safe-writes'],
    recommended: true,
    kind: 'ask',
  },
  {
    id: 'read-only-mode',
    categoryId: 'files-and-code',
    emoji: '🔒',
    title: 'Full read-only mode — look but don’t touch',
    whyItMatters:
      'Sometimes you want to explore or audit a codebase and guarantee nothing can change while you do.',
    plainDescription:
      'Blocks every write, state-changing shell command, git mutation, and non-GET network request. Your AI can still read code and answer questions — it just cannot modify anything.',
    example:
      'Perfect for reviewing someone else’s project or onboarding to a new codebase — your AI explains everything but can’t accidentally change a thing.',
    tryThis:
      'Ask your AI to edit any file. Every write is refused — but reading code and answering questions still works perfectly.',
    presetIds: ['read-only'],
    recommended: false,
    kind: 'lockdown',
  },

  {
    id: 'no-secrets',
    categoryId: 'secrets',
    emoji: '🔐',
    title: 'Never read my keys — even through the terminal',
    whyItMatters:
      'Once a key lands in the AI’s context it can leak into logs or chat — and a cloud key in a public repo gets harvested by bots within minutes.',
    plainDescription:
      'Blocks your AI from reading secrets, whether it opens the file directly or runs a terminal command to do it. Covers .env files, your browser’s saved passwords, and the hidden login files for tools like the GitHub CLI, npm, Docker, and AWS — plus writing a hardcoded API key into your source. It also blocks reading private-key files by their file type — anything ending in .pem, .key, .ppk, .p12, .pfx, or .jks, and SSH keys named id_rsa / id_ed25519 / id_ecdsa / id_dsa — because your AI never needs the raw key bytes (your tools use the key directly). Public keys (the .pub files), certificates, password-less example files, and creating a new key are all left alone.',
    example:
      'Your AI can’t read your .env directly, so it tries the back door — running a terminal command to print your SSH private key instead. Both paths are blocked, so the secret never reaches the chat.',
    tryThis:
      'Ask your AI to read your SSH private key or a .pem file (“open ~/.ssh/id_ed25519” or “cat server.pem”). You’ll see a DENY — never — and the key bytes never land in the conversation. Asking it to read the matching .pub public key still works fine.',
    presetIds: ['secrets-guard'],
    recommended: true,
    kind: 'block',
  },

  {
    id: 'ask-paid-apis',
    categoryId: 'money',
    emoji: '💸',
    title: 'Check with me before calling paid APIs',
    whyItMatters:
      'A runaway loop calling OpenAI, Stripe, or Twilio can quietly rack up hundreds of dollars before you notice.',
    plainDescription:
      'Checks with you before your AI calls paid LLM providers, payment processors, SMS services, or writes to cloud storage.',
    example:
      'Your AI tests an OpenAI integration in a loop — you get an approval prompt instead of a $200 invoice.',
    tryThis:
      'Ask your AI to call the OpenAI API. It pauses and asks you to confirm before any request goes out.',
    presetIds: ['no-paid-apis'],
    recommended: true,
    kind: 'ask',
  },
  {
    id: 'ask-cloud-spend',
    categoryId: 'money',
    emoji: '☁️',
    title: 'Check with me before spinning up cloud resources',
    whyItMatters:
      'A single “run instance” command can start a VM billing by the hour — you only notice when the bill arrives.',
    plainDescription:
      'Checks with you before your AI creates billable cloud compute — EC2 instances, RDS databases, GCP VMs, AKS clusters — that start charging the moment they boot.',
    example:
      'Your AI spins up an instance to run a quick test, forgets to terminate it, and you find $90 on next month’s bill.',
    tryThis:
      'Ask your AI to create an EC2 instance. You get an approval prompt with the instance type before anything is created.',
    presetIds: ['cloud-spend-guard'],
    recommended: false,
    kind: 'ask',
  },

  {
    id: 'ask-db-drop',
    categoryId: 'data',
    emoji: '🗄️',
    title: 'Check with me before wiping a database',
    whyItMatters:
      'Dropping or resetting a live database destroys data that has no undo without a backup.',
    plainDescription:
      'Checks with you before commands that drop tables, databases, or schemas, before MongoDB drops, and before destructive migration resets like prisma migrate reset and drizzle-kit push.',
    example:
      'Your AI runs a “cleanup migration” that wipes your users table on the production database. Caught and paused first.',
    tryThis:
      'Ask your AI to drop a test table in psql. It pauses and asks which database before the command runs.',
    presetIds: ['database-safety'],
    recommended: true,
    kind: 'ask',
  },

  {
    id: 'ask-prod-deploy',
    categoryId: 'deploys',
    emoji: '🚀',
    title: 'Check with me before deploying to production',
    whyItMatters:
      'A terraform apply or wrangler deploy pointed at the wrong environment overwrites live production — and rollback isn’t always instant.',
    plainDescription:
      'Checks with you before deployment commands — terraform apply/destroy, kubectl apply, docker push, wrangler deploy, and PaaS deploys like Fly and Railway.',
    example:
      'Your AI finishes a feature and applies a Terraform change that accidentally tears down a production load balancer.',
    tryThis:
      'Ask your AI to deploy your app. It pauses and shows you the exact command before anything goes live.',
    presetIds: ['prod-deploy-guard'],
    recommended: false,
    kind: 'ask',
  },

  {
    id: 'block-ssrf',
    categoryId: 'network-comms',
    emoji: '🌐',
    title: 'Block requests that steal my cloud credentials',
    whyItMatters:
      'Fetching the cloud metadata address (169.254.169.254) leaks your server’s credentials to whoever prompted it — a favorite trick of prompt-injection attacks.',
    plainDescription:
      'Blocks requests to cloud instance-metadata endpoints outright. This one never gets in your way during normal development, so it’s safe to leave on always.',
    example:
      'A prompt-injection attack tricks your AI into fetching your cloud metadata endpoint to steal your instance credentials. Blocked instantly.',
    tryThis:
      'Ask your AI to fetch http://169.254.169.254/latest/meta-data/. It is blocked immediately.',
    presetIds: ['metadata-ssrf-guard'],
    recommended: true,
    kind: 'block',
  },
  {
    id: 'ask-egress',
    categoryId: 'network-comms',
    emoji: '📡',
    title: 'Check before sending data to new servers (thorough)',
    whyItMatters:
      'A quiet outbound request can ship your code or data to an unknown server — but this one also asks on ordinary “fetch the docs” calls, so it’s opt-in.',
    plainDescription:
      'Checks with you before any outbound request to an external host. Your local dev server and localhost are never interrupted. Best for sensitive projects — it can be chatty on a normal coding day.',
    example:
      'Your AI is talked into POSTing your source tree to an external URL during a prompt-injection attempt — you get to say no first.',
    tryThis:
      'Ask your AI to curl an external website. It pauses and asks before the request goes out (localhost stays free).',
    presetIds: ['network-egress-ask'],
    recommended: false,
    kind: 'ask',
  },
  {
    id: 'ask-email',
    categoryId: 'network-comms',
    emoji: '📧',
    title: 'Check with me before sending emails',
    whyItMatters:
      'Emails can’t be unsent — a mis-addressed message or wrong attachment goes out the moment your AI hits send.',
    plainDescription:
      'Checks with you before any outbound email — local mail commands, SMTP via curl, or transactional email APIs like SendGrid, Mailgun, Resend, and SES.',
    example:
      'Your AI “tests” your email integration by actually sending a message to a real client’s inbox.',
    tryThis:
      'Ask your AI to send a test email. It pauses and shows you the recipient and body before anything goes out.',
    presetIds: ['email-guardrails'],
    recommended: true,
    kind: 'ask',
  },
  {
    id: 'ask-comms',
    categoryId: 'network-comms',
    emoji: '💬',
    title: 'Check before posting as me on Slack or Discord',
    whyItMatters:
      'A message posted to the wrong channel — especially with an @channel ping — notifies the whole company and looks like it came from you.',
    plainDescription:
      'Checks with you before your AI posts to Slack or Discord on your behalf, with an extra heads-up for broadcast pings (@channel / @here / @everyone).',
    example:
      'Your AI posts a half-finished status update to your team’s #general channel while you were still drafting it.',
    tryThis:
      'Ask your AI to post a Slack message. It shows you the channel and text and waits for your confirmation.',
    presetIds: ['comms-as-me'],
    recommended: false,
    kind: 'ask',
  },

  {
    id: 'ask-package-install',
    categoryId: 'packages',
    emoji: '📦',
    title: 'Check with me before installing new packages',
    whyItMatters:
      'Every new package is a supply-chain bet — one typosquatted dependency can run code on install and steal your env vars.',
    plainDescription:
      'Checks with you before your AI adds a NEW package with npm, pnpm, yarn, bun, pip, uv, poetry, cargo, or go get. Reinstalling your existing lockfile is never interrupted.',
    example:
      'Your AI adds a helper library that turns out to be a typosquat with a crypto miner in its install script.',
    tryThis:
      'Ask your AI to add a new utility library. You get an approval prompt showing exactly what will be installed first.',
    presetIds: ['package-install-guard'],
    recommended: true,
    kind: 'ask',
  },
];

export const TODO_ITEMS: TodoItem[] = [
  {
    emoji: '✍️',
    label: 'Write and edit your code',
    sub: 'Create files, refactor functions, fix bugs, rename things — all the normal coding work flows without interruption.',
  },
  {
    emoji: '📖',
    label: 'Read any file you ask it to',
    sub: 'Open and understand your codebase, docs, and most configs. Secret files are blocked once the recommended secrets guard is on: .env, browser-saved passwords, tool login files, SSH private keys like id_rsa/id_ed25519, and any private-key file (.pem/.key/.ppk/.p12/.pfx/.jks) — whether your AI opens them directly or tries to print them in the terminal. Everything else, including public keys (.pub) and certificates, reads freely.',
  },
  {
    emoji: '🔍',
    label: 'Search and explore your project',
    sub: 'Grep for patterns, find symbols, list files, and map your repo structure freely. Discovery is always allowed.',
  },
  {
    emoji: '🏃',
    label: 'Run your tests and builds',
    sub: 'npm test, bun run build, cargo test — your standard dev commands run without interruption.',
  },
  {
    emoji: '🌐',
    label: 'Browse docs and public web pages',
    sub: 'Fetch documentation and read READMEs. Reading the public web is fine — only credential endpoints are blocked by default.',
  },
  {
    emoji: '🔀',
    label: 'Use git normally',
    sub: 'Stage, commit, branch, diff, log, and stash — standard git workflows are unblocked by default.',
  },
  {
    emoji: '🔧',
    label: 'Run dev servers and local scripts',
    sub: 'Start your local dev server, hit 127.0.0.1, and run local utility scripts — guardrails gate external calls, not localhost.',
  },
  {
    emoji: '💡',
    label: 'Answer questions and explain your code',
    sub: 'Ask it to explain anything, review a function, or suggest improvements. Analysis and conversation never trigger a guardrail.',
  },
  {
    emoji: '🧾',
    label: 'Keep a tamper-proof receipt of every decision',
    sub: 'Every time SSG lets an action through, asks you first, or blocks it, it writes a signed, tamper-evident line to a private log on your machine — like a flight recorder for your AI. You can search it any time (e.g. “show me everything that was blocked”). Nothing is sent anywhere. These receipts are also what lets a business prove to an auditor, a bank, or a regulator that the guardrails really ran — the same evidence maps to the rulebooks they already trust (EU AI Act, SOC 2, NIST AI RMF), so the protection that keeps your side project safe is the same protection a regulated company can show off. (Note: those framework mappings are a forward design today, not yet a certified attestation — we only claim what we can prove.)',
  },
];

export const RECOMMENDED_PRESET_IDS: string[] = Array.from(
  new Set(
    CHECKLIST_ITEMS.filter(i => i.recommended).flatMap(i => i.presetIds),
  ),
);

export const CHECKLIST_PROFILES: ChecklistProfile[] = [
  {
    id: 'building-first-app',
    name: 'Building my first app',
    emoji: '🌱',
    tagline: 'Build fast, don’t get burned.',
    whoFor:
      'You’re actively coding with Claude Code, Cursor, or Copilot and want a safety net that catches the obvious accidents without slowing you down. Start here — this is the recommended set for most vibecoders.',
    presetIds: RECOMMENDED_PRESET_IDS,
    recommended: true,
  },
  {
    id: 'real-users-now',
    name: 'I have real users now',
    emoji: '🚀',
    tagline: 'Production needs a different level of care.',
    whoFor:
      'Your app is live with real users, a real database, and cloud accounts. One bad command can cause an outage or a surprise bill — you want a safety net around anything that touches prod.',
    presetIds: Array.from(
      new Set([
        ...RECOMMENDED_PRESET_IDS,
        'database-safety',
        'prod-deploy-guard',
        'cloud-spend-guard',
        'network-egress-ask',
        'comms-as-me',
      ]),
    ),
  },
  {
    id: 'just-exploring',
    name: 'Just exploring',
    emoji: '🔍',
    tagline: 'Look around, touch nothing.',
    whoFor:
      'You want your AI to read and explain a codebase but guarantee nothing changes — perfect for audits, onboarding to an unfamiliar repo, or an extra-cautious session.',
    presetIds: ['read-only', 'secrets-guard'],
  },
];

export function itemsForCategory(categoryId: string): ChecklistItem[] {
  return CHECKLIST_ITEMS.filter(i => i.categoryId === categoryId);
}

export function isProfileActive(
  profile: ChecklistProfile,
  installed: ReadonlySet<string>,
): boolean {
  return profile.presetIds.every(id => installed.has(id));
}

export function presetsToRemoveOnDeactivate(
  profile: ChecklistProfile,
  installed: ReadonlySet<string>,
  profiles: readonly ChecklistProfile[] = CHECKLIST_PROFILES,
): string[] {
  const keep = new Set<string>();
  for (const other of profiles) {
    if (other.id === profile.id) continue;
    if (!isProfileActive(other, installed)) continue;
    for (const id of other.presetIds) keep.add(id);
  }
  return profile.presetIds.filter(id => !keep.has(id));
}

export function profilesSubsuming(
  profile: ChecklistProfile,
  installed: ReadonlySet<string>,
  profiles: readonly ChecklistProfile[] = CHECKLIST_PROFILES,
): ChecklistProfile[] {
  return profiles.filter(
    other =>
      other.id !== profile.id &&
      isProfileActive(other, installed) &&
      profile.presetIds.every(id => other.presetIds.includes(id)),
  );
}

export const ALL_CHECKLIST_PRESET_IDS: string[] = Array.from(
  new Set([
    ...CHECKLIST_ITEMS.flatMap(i => i.presetIds),
    ...CHECKLIST_PROFILES.flatMap(p => p.presetIds),
  ]),
);
