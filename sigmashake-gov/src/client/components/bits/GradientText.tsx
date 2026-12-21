import { useState, type ReactNode } from "react";
import { glyphStops, loopStops, sweepStyle } from "../../lib/gradient-sweep";

interface GradientTextProps {
	children: ReactNode;
	className?: string;
	colors?: string[];
	animationSpeed?: number;
	showBorder?: boolean;
	direction?: "horizontal" | "vertical" | "diagonal";
	pauseOnHover?: boolean;
	yoyo?: boolean;
}

export default function GradientText({
	children,
	className = "",
	colors = ["var(--ds-text-primary)", "var(--ds-text-secondary)", "var(--ds-text-primary)"],
	animationSpeed = 8,
	showBorder = false,
	direction = "horizontal",
	pauseOnHover = false,
	yoyo = true,
}: GradientTextProps) {
	const [isPaused, setIsPaused] = useState(false);

	const opts = { direction, speed: animationSpeed, yoyo, paused: isPaused };
	const gradientStyle = sweepStyle(loopStops(colors), opts);
	const glyphStyle = sweepStyle(glyphStops(colors), opts);

	const handleMouseEnter = () => pauseOnHover && setIsPaused(true);
	const handleMouseLeave = () => pauseOnHover && setIsPaused(false);

	return (
		<div
			className={`relative mx-auto flex max-w-fit flex-row items-center justify-center rounded-[var(--ss-radius-md)] font-medium transition-shadow duration-500 overflow-hidden cursor-pointer ${showBorder ? "py-1 px-2" : ""} ${className}`}
			onMouseEnter={handleMouseEnter}
			onMouseLeave={handleMouseLeave}
		>
			{showBorder && (
				<div
					className="absolute inset-0 z-0 pointer-events-none rounded-[var(--ss-radius-md)]"
					style={gradientStyle}
				>
					<div
						className="absolute bg-[var(--ds-bg-canvas)] rounded-[var(--ss-radius-md)] z-[-1]"
						style={{
							width: "calc(100% - 2px)",
							height: "calc(100% - 2px)",
							left: "50%",
							top: "50%",
							transform: "translate(-50%, -50%)",
						}}
					/>
				</div>
			)}
			<div
				className="inline-block relative z-2 text-transparent bg-clip-text"
				style={{ ...glyphStyle, WebkitBackgroundClip: "text" }}
			>
				{children}
			</div>
		</div>
	);
}
