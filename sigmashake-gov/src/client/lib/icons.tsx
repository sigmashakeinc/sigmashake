import type { ReactNode, SVGProps } from "react";

export interface IconProps extends SVGProps<SVGSVGElement> {
	size?: number | string;
}

function Icon({
	size = 24,
	children,
	...rest
}: IconProps & { children: ReactNode }) {
	return (
		<svg
			xmlns="http://www.w3.org/2000/svg"
			width={size}
			height={size}
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth={2}
			strokeLinecap="round"
			strokeLinejoin="round"
			aria-hidden="true"
			{...rest}
		>
			{children}
		</svg>
	);
}

export const Check = (p: IconProps) => (
	<Icon {...p}>
		<path d="M20 6 9 17l-5-5" />
	</Icon>
);

export const X = (p: IconProps) => (
	<Icon {...p}>
		<path d="M18 6 6 18" />
		<path d="m6 6 12 12" />
	</Icon>
);

export const Download = (p: IconProps) => (
	<Icon {...p}>
		<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
		<path d="M7 10l5 5 5-5" />
		<path d="M12 15V3" />
	</Icon>
);

export const Upload = (p: IconProps) => (
	<Icon {...p}>
		<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
		<path d="M17 8l-5-5-5 5" />
		<path d="M12 3v12" />
	</Icon>
);

export const Save = (p: IconProps) => (
	<Icon {...p}>
		<path d="M15.2 3a2 2 0 0 1 1.4.6l3.8 3.8a2 2 0 0 1 .6 1.4V19a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2z" />
		<path d="M17 21v-7a1 1 0 0 0-1-1H8a1 1 0 0 0-1 1v7" />
		<path d="M7 3v4a1 1 0 0 0 1 1h7" />
	</Icon>
);

export const Pencil = (p: IconProps) => (
	<Icon {...p}>
		<path d="M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z" />
		<path d="m15 5 4 4" />
	</Icon>
);

export const RotateCcw = (p: IconProps) => (
	<Icon {...p}>
		<path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8" />
		<path d="M3 3v5h5" />
	</Icon>
);

export const Trash2 = (p: IconProps) => (
	<Icon {...p}>
		<path d="M3 6h18" />
		<path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6" />
		<path d="M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
		<path d="M10 11v6" />
		<path d="M14 11v6" />
	</Icon>
);

export const Plus = (p: IconProps) => (
	<Icon {...p}>
		<path d="M12 5v14" />
		<path d="M5 12h14" />
	</Icon>
);

export const GripHorizontal = (p: IconProps) => (
	<Icon {...p}>
		<circle cx="12" cy="9" r="1" />
		<circle cx="19" cy="9" r="1" />
		<circle cx="5" cy="9" r="1" />
		<circle cx="12" cy="15" r="1" />
		<circle cx="19" cy="15" r="1" />
		<circle cx="5" cy="15" r="1" />
	</Icon>
);
