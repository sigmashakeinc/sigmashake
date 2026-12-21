const INVISIBLE = /[\p{Cf}\p{Cc}\p{Zl}\p{Zp}\p{Zs}\p{Default_Ignorable_Code_Point}⠀]/u;

function isHidden(ch: string, c: number): boolean {
	if (c === 0x09 || c === 0x0a || c === 0x20) return false;
	return INVISIBLE.test(ch);
}

export function sanitize(text: string): string {
	let out = "";
	for (const ch of text) {
		const c = ch.codePointAt(0) ?? 0;
		const hex = c.toString(16).toUpperCase();
		if (!isHidden(ch, c)) out += ch;
		else out += c > 0xffff ? `\\u{${hex}}` : `\\u${hex.padStart(4, "0")}`;
	}
	return out;
}

export function ruleText(text: string): string {
	return sanitize(text.replace(/\r\n/g, "\n"));
}
