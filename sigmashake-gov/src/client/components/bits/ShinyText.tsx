import { inkIfRed } from "../../lib/red-tone";
import { withDefaults } from "./lib/with-defaults";

interface ShinyTextProps {
	text: string;
	disabled?: boolean;
	speed?: number;
	className?: string;
	color?: string;
	shineColor?: string;
	spread?: number;
	yoyo?: boolean;
	pauseOnHover?: boolean;
	direction?: "left" | "right";
	delay?: number;
}

const SHINY_DEFAULTS = {
	className: "",
	color: "var(--ds-text-secondary)",
} satisfies Partial<ShinyTextProps>;

export default function ShinyText(rawProps: ShinyTextProps) {
	const { text, className, color } = withDefaults(rawProps, SHINY_DEFAULTS);

	return (
		<span className={`inline-block ${className}`} style={{ color: inkIfRed(color) }}>
			{text}
		</span>
	);
}
