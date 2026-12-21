export interface ProjectSessionRow {
  id: string;
  title?: string;
  project?: string;
  dormant?: boolean;
}

export interface ProjectGateJob {
  gate: string;
  role: string;
  label: string;
  term: string;
  project?: string;
}

export interface ProjectBoardClaim {
  workId: string;
  project: string;
  host?: string;
  agent?: string;
  message?: string;
}

export interface ProjectCollisions {
  sessions: ProjectSessionRow[];
  jobs: ProjectGateJob[];
  claims: ProjectBoardClaim[];
  total: number;
}

export interface ProjectChipMeta {
  text: string;
  title: string;
  ariaLabel: string;
  level: 'ok' | 'collision';
  count: number;
}

const PREFIX = 'sigmashake-';
const ROOT_PROJECT = 'sigmashake-mono';
const NAME_LIMIT = 5;

export function shortProjectName(project: string | undefined): string {
  if (!project || project === 'unknown') return '';
  return project.startsWith(PREFIX) ? project.slice(PREFIX.length) : project;
}

export function isCollidableProject(project: string | undefined): boolean {
  return !!project && project !== 'unknown' && project !== ROOT_PROJECT;
}

export function projectCollisions(
  selfId: string,
  project: string | undefined,
  sessions: readonly ProjectSessionRow[],
  jobs: readonly ProjectGateJob[],
  claims: readonly ProjectBoardClaim[],
): ProjectCollisions {
  if (!isCollidableProject(project)) {
    return { sessions: [], jobs: [], claims: [], total: 0 };
  }
  const sameSessions = sessions.filter(
    (row) => row.id !== selfId && !row.dormant && row.project === project,
  );
  const sameJobs = jobs.filter((job) => {
    if (job.term === selfId) return false;
    const jobProject = job.project || sessions.find((row) => row.id === job.term)?.project;
    return jobProject === project;
  });
  const sameClaims = claims.filter((claim) => claim.project === project);
  return {
    sessions: sameSessions,
    jobs: sameJobs,
    claims: sameClaims,
    total: sameSessions.length + sameJobs.length + sameClaims.length,
  };
}

function listNames(names: string[]): string {
  const shown = names.slice(0, NAME_LIMIT).join(', ');
  const extra = names.length - NAME_LIMIT;
  return extra > 0 ? `${shown}, +${extra} more` : shown;
}

function sourceText(projectSource: string | undefined): string {
  if (!projectSource) return '';
  if (projectSource === 'activity') return ' (from agent activity)';
  if (projectSource === 'cwd') return ' (from cwd)';
  return '';
}

export function projectChipMeta(
  project: string | undefined,
  projectSource: string | undefined,
  collisions: ProjectCollisions,
): ProjectChipMeta | null {
  const text = shortProjectName(project);
  if (!text || !project) return null;

  const level: ProjectChipMeta['level'] = collisions.total > 0 ? 'collision' : 'ok';
  const lines: string[] = [];

  const rootNote = project === ROOT_PROJECT ? ' (repo root: no sub-project yet)' : '';
  lines.push(`Project: ${project}${sourceText(projectSource)}${rootNote}`);

  if (collisions.sessions.length > 0) {
    const names = collisions.sessions.map((row) => row.title || row.id);
    lines.push(`Other sessions: ${listNames(names)}`);
  }
  if (collisions.jobs.length > 0) {
    const names = collisions.jobs.map((job) => `${job.gate} ${job.role} ${job.label}`);
    lines.push(`Gate jobs: ${listNames(names)}`);
  }
  if (collisions.claims.length > 0) {
    const names = collisions.claims.map((claim) =>
      claim.host ? `${claim.workId} (${claim.host})` : claim.workId,
    );
    lines.push(`Board claims: ${listNames(names)}`);
    lines.push("A board claim can be this session's own claim.");
  }

  const ariaLabel =
    level === 'collision'
      ? `Project ${text}, ${collisions.total} collisions`
      : `Project ${text}`;

  return {
    text,
    title: lines.join('\n'),
    ariaLabel,
    level,
    count: collisions.total,
  };
}
