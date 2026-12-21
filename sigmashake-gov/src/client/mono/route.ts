export const MAX_SESSIONS = 4;

const MAX_MATCHES = 8;

export interface MonoProject {
	slug: string;
	dir: string;
	description: string;
}

export interface ProjectMatch {
	slug: string;
	score: number;
	reason: string;
}

export interface RoutePlan {
	goal: string;
	matches: ProjectMatch[];
	selected: string[];
}

const MIN_SELECT_SCORE = 2;

const SELECT_RATIO = 0.5;

const NAME_WEIGHT = 3;
const DESCRIPTION_WEIGHT = 1;

const STOPWORDS = new Set([
	"a", "an", "and", "are", "as", "at", "be", "by", "can", "do", "for", "from",
	"in", "into", "is", "it", "me", "my", "of", "on", "or", "our", "so", "that",
	"the", "this", "to", "up", "us", "we", "with", "all", "add", "fix", "make",
	"new", "use", "please", "sigmashake",
]);

export function stripPrefix(slug: string): string {
	return slug.startsWith("sigmashake-") ? slug.slice("sigmashake-".length) : slug;
}

export function tokenize(text: string): Set<string> {
	const out = new Set<string>();
	for (const raw of text.toLowerCase().split(/[^a-z0-9]+/)) {
		if (raw.length < 2 || STOPWORDS.has(raw)) continue;
		const token =
			raw.length > 3 && raw.endsWith("s") && !raw.endsWith("ss")
				? raw.slice(0, -1)
				: raw;
		out.add(token);
	}
	return out;
}

function shared(goal: Set<string>, other: Set<string>): string[] {
	return [...goal].filter((token) => other.has(token));
}

function scoreProject(
	goal: Set<string>,
	project: MonoProject,
): ProjectMatch | null {
	const nameHits = shared(goal, tokenize(stripPrefix(project.slug)));
	const descHits = shared(goal, tokenize(project.description)).filter(
		(token) => !nameHits.includes(token),
	);
	const score =
		nameHits.length * NAME_WEIGHT + descHits.length * DESCRIPTION_WEIGHT;
	if (score === 0) return null;
	const parts: string[] = [];
	if (nameHits.length > 0) parts.push(`name: ${nameHits.join(", ")}`);
	if (descHits.length > 0) parts.push(`description: ${descHits.join(", ")}`);
	return { slug: project.slug, score, reason: parts.join("; ") };
}

export function routeGoal(
	goal: string,
	projects: readonly MonoProject[],
): RoutePlan {
	const tokens = tokenize(goal);
	const matches: ProjectMatch[] = [];
	for (const project of projects) {
		const match = scoreProject(tokens, project);
		if (match) matches.push(match);
	}
	matches.sort((a, b) => b.score - a.score || a.slug.localeCompare(b.slug));
	const top = matches.slice(0, MAX_MATCHES);
	const topScore = top[0]?.score ?? 0;
	return {
		goal,
		matches: top,
		selected: top
			.filter(
				(match) =>
					match.score >= MIN_SELECT_SCORE &&
					match.score > topScore * SELECT_RATIO,
			)
			.slice(0, MAX_SESSIONS)
			.map((match) => match.slug),
	};
}
