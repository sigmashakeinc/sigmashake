import { avatarOf } from "./conversation-model";

export function InboxAvatar({ sender, size = "md" }: { sender: string; size?: "md" | "lg" }) {
	const { initial, tone } = avatarOf(sender);
	return (
		<span
			aria-hidden="true"
			className={size === "lg" ? "ri-dm-avatar ri-dm-avatar-lg" : "ri-dm-avatar"}
			data-tone={tone}
			data-len={initial.length}
		>
			{initial}
		</span>
	);
}
