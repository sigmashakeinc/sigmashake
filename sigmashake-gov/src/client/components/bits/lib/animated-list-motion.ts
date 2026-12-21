export const ANIMATED_LIST_FROM_SCALE = 0.7;
export const ANIMATED_LIST_ENTER_MS = 200;

export function animatedListEnterFrames(): Keyframe[] {
	return [
		{opacity: 0, transform: `scale(${ANIMATED_LIST_FROM_SCALE})`},
		{opacity: 1, transform: "none"},
	];
}

export function animatedListLeaveFrames(): Keyframe[] {
	return [
		{opacity: 1, transform: "none"},
		{opacity: 0, transform: `scale(${ANIMATED_LIST_FROM_SCALE})`},
	];
}
