import logo32 from "./sigma-logo-32.png?inline";
import logo64 from "./sigma-logo-64.png?inline";
import logo128 from "./sigma-logo-128.png?inline";
import "./brand.css";

export const BRAND_LOGO_32 = logo32;
export const BRAND_LOGO_64 = logo64;
export const BRAND_LOGO_128 = logo128;

export const BRAND_LOGO_DEFAULT_SIZE = 28;

export interface BrandLogoSources {
	src: string;
	srcSet: string;
}

export function brandLogoSources(size: number): BrandLogoSources {
	if (size <= 32) {
		return { src: logo32, srcSet: `${logo32} 1x, ${logo64} 2x` };
	}
	return { src: logo64, srcSet: `${logo64} 1x, ${logo128} 2x` };
}

export interface BrandLogoProps {
	size?: number;
	decorative?: boolean;
	className?: string;
}

export function BrandLogo({
	size = BRAND_LOGO_DEFAULT_SIZE,
	decorative = false,
	className,
}: BrandLogoProps) {
	const { src, srcSet } = brandLogoSources(size);
	return (
		<img
			className={className ? `ss-brand-logo ${className}` : "ss-brand-logo"}
			src={src}
			srcSet={srcSet}
			width={size}
			height={size}
			alt={decorative ? "" : "SigmaShake"}
			{...(decorative ? { "aria-hidden": true } : {})}
			draggable={false}
		/>
	);
}
