import {execFileSync} from "node:child_process";
import path from "node:path";
import {fileURLToPath} from "node:url";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import {defineConfig, type ProxyOptions} from "vite";
import {faceApiStubPath, reactBitsPatches} from "./vite.reactbits-patches.ts";
import {spaSourceStampPlugin} from "./scripts/spa-source-stamp.ts";

const govRoot = path.dirname(fileURLToPath(import.meta.url));
const designRoot = path.resolve(govRoot, "../sigmashake-design");
const reactBitsRoot = path.resolve(designRoot, "vendor/react-bits");

const devTarget = process.env.SSG_DEV_TARGET ?? "http://127.0.0.1:5599";

function readDashboardToken(): string {
	try {
		return execFileSync("ssg", ["dashboard", "token"], {
			encoding: "utf8",
			stdio: ["ignore", "pipe", "ignore"],
			timeout: 5000,
		}).trim();
	} catch {
		console.warn(
			"[dev:client] `ssg dashboard token` failed. Start `ssg serve` first. API calls will get 401.",
		);
		return "";
	}
}

function devProxy(token: string): Record<string, ProxyOptions> {
	const entry: ProxyOptions = {
		target: devTarget,
		changeOrigin: true,
		ws: true,
		configure: (proxy) => {
			const decorate = (req: {
				setHeader(name: string, value: string): unknown;
			}) => {
				if (token) req.setHeader("X-SigmaShake-Token", token);
				req.setHeader("Origin", devTarget);
			};
			proxy.on("proxyReq", decorate);
			proxy.on("proxyReqWs", decorate);
		},
	};
	return {"/api": entry, "/ws": entry};
}

export default defineConfig(({command}) => ({
	root: "src/client",
	plugins: [
		...reactBitsPatches,
		react(),
		tailwindcss(),
		spaSourceStampPlugin(govRoot),
	],
	resolve: {
		alias: {
			"@ssdesign": designRoot,
			"@reactbits": reactBitsRoot,
			"face-api.js": faceApiStubPath,
		},
		dedupe: [
			"react",
			"react-dom",
			"three",
			"ogl",
			"postprocessing",
			"gsap",
			"@react-three/fiber",
			"@react-three/drei",
			"@react-three/postprocessing",
			"vgpu",
		],
	},
	build: {
		outDir: "../../public",
		emptyOutDir: true,
		cssCodeSplit: false,
		rollupOptions: {
			output: {
				entryFileNames: "assets/app.js",
				chunkFileNames: "assets/chunk-[name]-[hash].js",
				assetFileNames: (info) => {
					if (info.name?.endsWith(".css")) return "assets/app.css";
					return "assets/[name][extname]";
				},
			},
		},
	},
	server: {
		fs: {
			allow: [
				govRoot,
				path.resolve(govRoot, "../shared/sigmabots"),
				path.resolve(govRoot, "../sigmashake-framework/generated/ts"),
				designRoot,
			],
		},
		proxy: command === "serve" ? devProxy(readDashboardToken()) : {},
	},
}));
