import { useEffect, useState } from "react";
import { Button } from "../ui/button";
import { TagPill, TagPillList } from "../ui/tag-pill";
import { InboxAvatar } from "./InboxAvatar";
import { fetchThread, threadCacheGet, threadCacheSet, threadKeyOf } from "./thread-client";
import {
	absoluteTime,
	groupMessages,
	mergedNote,
	relativeTime,
	timeMsOf,
	type ThreadMessage,
	type ThreadReply,
	type ThreadRole,
	type ThreadSummary,
} from "./thread-model";
import { ruleText, sanitize } from "./untrusted-text";

export interface ThreadRuleBlock {
	ruleId: string;
	change: string;
	newText: string;
}

const EVIDENCE_LABEL_MAX = 80;

function clipped(text: string, max: number): string {
	return text.length > max ? `${text.slice(0, max)}…` : text;
}

function MessageTime({ ts, now, className }: { ts: string; now: number; className: string }) {
	const relative = relativeTime(ts, now);
	if (relative === "") return null;
	const abs = absoluteTime(ts);
	const ms = timeMsOf(ts);
	return (
		<time
			className={className}
			title={abs === "" ? undefined : abs}
			dateTime={ms === null ? undefined : new Date(ms).toISOString()}
		>
			{relative}
		</time>
	);
}

function Avatar({ author, role }: { author: string; role: ThreadRole }) {
	return <InboxAvatar sender={role === "ssg" ? "ssg" : author} size="lg" />;
}

function RoleTag({ role }: { role: ThreadRole }) {
	return role === "ssg" ? <TagPill label="SSG" tone="info" title="Written by ssg" /> : <TagPill label="Agent" tone="neutral" title="Written by an agent" />;
}

function RuleEmbed({ blocks }: { blocks: readonly ThreadRuleBlock[] }) {
	if (blocks.length === 0) return null;
	return (
		<>
			{blocks.map((block, index) => (
				<figure key={`${block.ruleId}-${index}`} className="ri-embed">
					<figcaption className="ri-embed-cap">
						{sanitize(block.ruleId)} · {sanitize(block.change)}
					</figcaption>
					<pre tabIndex={0} role="group" aria-label={`Proposed rule ${sanitize(block.ruleId)}`} className="ri-code">
						{ruleText(block.newText)}
					</pre>
				</figure>
			))}
		</>
	);
}

interface MessageProps {
	message: ThreadMessage;
	head: boolean;
	now: number;
	embed: readonly ThreadRuleBlock[];
	full: boolean;
}

function MessageBody({
	message,
	embed,
	run,
	full,
}: {
	message: ThreadMessage;
	embed: readonly ThreadRuleBlock[];
	run: string;
	full: boolean;
}) {
	return (
		<>
			<p className="ss-msg-text ri-msg-text">{message.text}</p>
			{message.evidence.length > 0 && (
				<TagPillList label="Evidence">
					{message.evidence.map((item, index) => (
						<TagPill
							key={`${item}-${index}`}
							label={full ? item : clipped(item, EVIDENCE_LABEL_MAX)}
							title={item}
							className={full ? "ri-pill-full" : undefined}
						/>
					))}
				</TagPillList>
			)}
			{run !== "" && <p className="ss-msg-time ri-msg-run">{`run ${run}`}</p>}
			<RuleEmbed blocks={embed} />
		</>
	);
}

function Message({ message, head, now, embed, full }: MessageProps) {
	return (
		<>
			<div className={head ? "ss-msg" : "ss-msg ss-msg-compact"} data-role={message.role}>
				{head ? (
					<Avatar author={message.author} role={message.role} />
				) : (
					<MessageTime ts={message.ts} now={now} className="ss-msg-time" />
				)}
				<div className="ss-msg-body">
					{head && (
						<div className="ss-msg-meta">
							<span className="ss-msg-author">{message.author === "" ? "unknown" : message.author}</span>
							<RoleTag role={message.role} />
							<MessageTime ts={message.ts} now={now} className="ss-msg-time" />
						</div>
					)}
					<MessageBody message={message} embed={embed} run={head ? message.run : ""} full={full} />
				</div>
			</div>
			{message.stale && (
				<p role="note" className="ss-msg-divider ri-stale">
					Rule changed after this message
				</p>
			)}
		</>
	);
}

export interface ThreadViewProps {
	reply: ThreadReply;
	blocks?: readonly ThreadRuleBlock[];
	now?: number;
	full?: boolean;
}

export function ThreadView({ reply, blocks = [], now = Date.now(), full = false }: ThreadViewProps) {
	const groups = groupMessages(reply.messages);
	const note = mergedNote(reply.merged);
	const first = reply.messages[0];
	return (
		<div
			className="ss-thread ri-thread-view"
			// biome-ignore lint/a11y/noNoninteractiveTabindex: a scroll region needs a tab stop
			tabIndex={0}
			role="region"
			aria-label="Reason thread"
		>
			{note !== "" && <p className="ss-thread-divider ri-merged">{note}</p>}
			{reply.messages.length === 0 && <p className="ri-thread-note">No messages in this thread yet.</p>}
			{groups.length > 0 && (
				<ul aria-label="Why this rule was proposed" className="ri-thread-list">
					{groups.map((group, groupIndex) => (
						<li key={groupIndex} className="ss-msg-group">
							{group.messages.map((message, index) => (
								<Message
									key={index}
									message={message}
									head={index === 0}
									now={now}
									embed={message === first ? blocks : []}
									full={full}
								/>
							))}
						</li>
					))}
				</ul>
			)}
		</div>
	);
}

type ThreadState =
	| { kind: "loading"; forKey: string }
	| { kind: "ready"; forKey: string; reply: ThreadReply }
	| { kind: "error"; forKey: string; message: string };

function useThreadLoad(id: string, key: string, open: boolean) {
	const [state, setState] = useState<ThreadState>({ kind: "loading", forKey: "" });
	const [attempt, setAttempt] = useState(0);
	const cached = open ? threadCacheGet(key) : undefined;

	useEffect(() => {
		if (!open || threadCacheGet(key) !== undefined) return;
		const controller = new AbortController();
		setState({ kind: "loading", forKey: key });
		void fetchThread(id, controller.signal).then((result) => {
			if (controller.signal.aborted) return;
			if (result.ok) {
				threadCacheSet(key, result.reply);
				setState({ kind: "ready", forKey: key, reply: result.reply });
			} else {
				setState({ kind: "error", forKey: key, message: result.message });
			}
		});
		return () => controller.abort();
	}, [open, id, key, attempt]);

	const shown: ThreadState =
		cached !== undefined
			? { kind: "ready", forKey: key, reply: cached }
			: state.forKey === key
				? state
				: { kind: "loading", forKey: key };
	return { shown, retry: (): void => setAttempt((n) => n + 1) };
}

function ThreadPanel(p: { state: ThreadState; blocks: readonly ThreadRuleBlock[]; full: boolean; onRetry(): void }) {
	const { state } = p;
	if (state.kind === "loading") {
		return (
			<p role="status" className="ri-thread-note">
				Loading the thread…
			</p>
		);
	}
	if (state.kind === "error") {
		return (
			<div className="ri-thread-error">
				<p role="alert" className="ri-thread-note">
					{state.message}
				</p>
				<Button type="button" variant="outline" size="sm" onClick={p.onRetry}>
					Retry
				</Button>
			</div>
		);
	}
	return <ThreadView reply={state.reply} blocks={p.blocks} full={p.full} />;
}

export interface ThreadConversationProps {
	id: string;
	sha: string;
	thread: ThreadSummary;
}

export function ThreadConversation({ id, sha, thread }: ThreadConversationProps) {
	const key = threadKeyOf(id, sha, thread.count);
	const { shown, retry } = useThreadLoad(id, key, true);
	return <ThreadPanel state={shown} blocks={[]} full onRetry={retry} />;
}
