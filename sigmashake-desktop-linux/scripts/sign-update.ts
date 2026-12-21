#!/usr/bin/env bun

import { createHash } from "node:crypto";
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";

interface Args {
	updateJson: string;
	tarball: string;
	out: string;
	kid: string;
}

const FLAG_KEYS: ReadonlyMap<string, keyof Args> = new Map([
	["--update-json", "updateJson"],
	["--tarball", "tarball"],
	["--out", "out"],
	["--kid", "kid"],
]);

function parseArgs(argv: string[]): Args {
	const out: Partial<Args> = {};
	for (let i = 0; i < argv.length; i++) {
		const k = argv[i];
		const v = argv[i + 1];
		if (!k?.startsWith("--") || !v) continue;
		const key = FLAG_KEYS.get(k);
		if (key) out[key] = v;
		i++;
	}
	requireArgs(out);
	out.kid ??= "desktop-update-v1";
	return out as Args;
}

function requireArgs(out: Partial<Args>): void {
	for (const k of ["updateJson", "tarball", "out"] as const) {
		if (!out[k])
			throw new Error(
				`missing --${k.replace("updateJson", "update-json")} argument`,
			);
	}
}

function fromHex(hex: string): Uint8Array {
	if (hex.length % 2 !== 0) throw new Error("invalid hex string length");
	const buf = new Uint8Array(hex.length / 2);
	for (let i = 0; i < buf.length; i++)
		buf[i] = parseInt(hex.slice(i * 2, i * 2 + 2), 16);
	return buf;
}

function toHex(buf: ArrayBuffer | Uint8Array): string {
	const bytes = buf instanceof Uint8Array ? buf : new Uint8Array(buf);
	let out = "";
	for (const b of bytes) out += b.toString(16).padStart(2, "0");
	return out;
}

async function signHex(
	message: string,
	privateKeyHex: string,
): Promise<string> {
	const key = await crypto.subtle.importKey(
		"pkcs8",
		fromHex(privateKeyHex) as unknown as ArrayBuffer,
		{ name: "Ed25519" },
		false,
		["sign"],
	);
	const sig = await crypto.subtle.sign(
		{ name: "Ed25519" },
		key,
		new TextEncoder().encode(message) as unknown as ArrayBuffer,
	);
	return toHex(sig);
}

function sha256HexSync(data: Uint8Array | Buffer): string {
	return createHash("sha256").update(data).digest("hex");
}

function canonicalManifest(
	schema: number,
	version: string,
	hash: string,
	platform: string,
	tarSha256: string,
): string {
	return JSON.stringify([schema, version, hash, platform, tarSha256]);
}

async function main(): Promise<void> {
	const args = parseArgs(process.argv.slice(2));

	const keyPath =
		process.env.DESKTOP_UPDATE_KEY_PATH ??
		join(homedir(), ".sigmashake", "keys", "desktop-update.key");
	if (!existsSync(keyPath)) {
		console.error(`[sign-update] ERROR: private key not found at ${keyPath}`);
		console.error(
			`  Set DESKTOP_UPDATE_KEY_PATH or run the bootstrap-update-key command.`,
		);
		process.exit(1);
	}
	const privKeyHex = readFileSync(keyPath, "utf8").trim();
	if (!/^[0-9a-fA-F]+$/.test(privKeyHex)) {
		console.error(
			`[sign-update] ERROR: key file at ${keyPath} is not valid hex`,
		);
		process.exit(1);
	}

	if (!existsSync(args.updateJson)) {
		console.error(
			`[sign-update] ERROR: --update-json not found: ${args.updateJson}`,
		);
		process.exit(1);
	}
	const updateManifest: {
		version: string;
		hash: string;
		platform: string;
		arch: string;
	} = JSON.parse(readFileSync(args.updateJson, "utf8"));

	if (!existsSync(args.tarball)) {
		console.error(`[sign-update] ERROR: --tarball not found: ${args.tarball}`);
		process.exit(1);
	}
	const tarGzBytes = readFileSync(args.tarball);

	let tarBytes: Buffer | Uint8Array;
	if (
		typeof (
			globalThis as unknown as {
				Bun?: { gunzipSync?: (b: Uint8Array) => Uint8Array };
			}
		).Bun?.gunzipSync === "function"
	) {
		tarBytes = (
			globalThis as unknown as {
				Bun: { gunzipSync: (b: Uint8Array) => Uint8Array };
			}
		).Bun.gunzipSync(new Uint8Array(tarGzBytes));
	} else {
		const { gunzipSync } = await import("node:zlib");
		tarBytes = gunzipSync(tarGzBytes);
	}
	const tarSha256 = sha256HexSync(tarBytes as Buffer);

	const schema = 1;
	const platformTriple = `${updateManifest.platform}-${updateManifest.arch}`;
	const canonical = canonicalManifest(
		schema,
		updateManifest.version,
		updateManifest.hash,
		platformTriple,
		tarSha256,
	);

	const signature = await signHex(canonical, privKeyHex);

	const sigDoc = {
		schema,
		kid: args.kid,
		manifest: {
			schema,
			version: updateManifest.version,
			hash: updateManifest.hash,
			platform: platformTriple,
			tar_sha256: tarSha256,
		},
		signature,
	};

	writeFileSync(args.out, JSON.stringify(sigDoc, null, 2) + "\n", {
		mode: 0o644,
	});

	console.log(
		`[sign-update] signed ${updateManifest.version} (${platformTriple}) → ${args.out}`,
	);
	console.log(
		`[sign-update] tar_sha256=${tarSha256.slice(0, 16)}... sig=${signature.slice(0, 16)}...`,
	);
}

main().catch((e) => {
	console.error(
		"[sign-update] threw:",
		e instanceof Error ? e.message : String(e),
	);
	process.exit(1);
});
