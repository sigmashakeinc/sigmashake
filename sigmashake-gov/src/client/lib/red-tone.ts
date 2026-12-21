export const INK_TOKEN = "var(--ds-text-primary)";

export const CANVAS_INK = "#e5e7eb";

const RED_TOKEN_RE =
	/var\(--(?:ds-decision-block|ds-color-danger(?:-hover)?|color-decision-block|color-hig-red|color-hig-pink|color-error|color-danger|ss-decision-block|ss-brand|ss-accent|color-brand|color-accent)\)/;

function isRedHex(color: string): boolean {
	const m = /^#([0-9a-f]{3}|[0-9a-f]{6})(?:[0-9a-f]{2})?$/i.exec(color.trim());
	if (!m) return false;
	let h = m[1]!;
	if (h.length === 3) h = [...h].map((c) => c + c).join("");
	const r = parseInt(h.slice(0, 2), 16) / 255;
	const g = parseInt(h.slice(2, 4), 16) / 255;
	const b = parseInt(h.slice(4, 6), 16) / 255;
	const max = Math.max(r, g, b);
	const min = Math.min(r, g, b);
	const d = max - min;
	if (d < 0.2) return false;
	let hue: number;
	if (max === r) hue = ((g - b) / d + 6) % 6;
	else if (max === g) hue = (b - r) / d + 2;
	else hue = (r - g) / d + 4;
	hue *= 60;
	return hue >= 340 || hue <= 20;
}

function isRedHue(hue: number, chroma: number): boolean {
	if (chroma < 0.2) return false;
	const h = ((hue % 360) + 360) % 360;
	return h >= 340 || h <= 20;
}

function isRedFunction(color: string): boolean {
	const rgb = /^rgba?\(\s*(\d+(?:\.\d+)?)[\s,]+(\d+(?:\.\d+)?)[\s,]+(\d+(?:\.\d+)?)/i.exec(color.trim());
	if (rgb) {
		return isRedHex(
			"#" +
				[rgb[1], rgb[2], rgb[3]]
					.map((n) => Math.min(255, Math.round(Number(n))).toString(16).padStart(2, "0"))
					.join(""),
		);
	}
	const hsl = /^hsla?\(\s*(-?\d+(?:\.\d+)?)(?:deg)?[\s,]+(\d+(?:\.\d+)?)%[\s,]+(\d+(?:\.\d+)?)%/i.exec(color.trim());
	if (hsl) {
		const s = Number(hsl[2]) / 100;
		const l = Number(hsl[3]) / 100;
		const chroma = (1 - Math.abs(2 * l - 1)) * s;
		return isRedHue(Number(hsl[1]), chroma);
	}
	return false;
}

export function isRedTone(color: string): boolean {
	return RED_TOKEN_RE.test(color) || isRedHex(color) || isRedFunction(color);
}

export function inkIfRed(color: string, ink: string = INK_TOKEN): string {
	return isRedTone(color) ? ink : color;
}

export function canvasTextFill(color: string, ink: string = CANVAS_INK): string {
	return inkIfRed(color, ink);
}

export function canvasTextTint(color: string, alphaHex: string): string {
	return `${canvasTextFill(color)}${alphaHex}`;
}
