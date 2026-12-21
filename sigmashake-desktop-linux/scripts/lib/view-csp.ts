export const META_CSP = [
	"default-src 'none'",
	"script-src 'self'",
	"style-src 'self'",
	"img-src 'self' data:",
	"font-src 'self'",
	"connect-src 'self'",
	"base-uri 'none'",
	"form-action 'none'",
	"object-src 'none'",
].join("; ");

const ANY_CSP_META_RE =
	/<meta\b[^>]*http-equiv\s*=\s*["']?Content-Security-Policy["']?[^>]*>\s*/gi;
const CHARSET_META_RE = /<meta\s+charset\b[^>]*>/i;
const HEAD_OPEN_RE = /<head\b[^>]*>/i;
const INLINE_CODE_RE =
	/<script(\s[^>]*)?>\s*[^<\s]|<style[\s>]|\sstyle\s*=|\son[a-z]+\s*=/is;

export function findInlineCode(html: string): string | null {
	const m = INLINE_CODE_RE.exec(html);
	return m ? m[0] : null;
}

export function injectCspMeta(html: string): string {
	const tag = `<meta http-equiv="Content-Security-Policy" content="${META_CSP}" />`;
	const clean = html.replace(ANY_CSP_META_RE, "");
	const anchor = CHARSET_META_RE.exec(clean) ?? HEAD_OPEN_RE.exec(clean);
	if (!anchor) {
		throw new Error(
			"the page has no head element: cannot add the CSP meta tag",
		);
	}
	const at = anchor.index + anchor[0].length;
	return `${clean.slice(0, at)}\n    ${tag}${clean.slice(at)}`;
}
