import { csrfToken } from "./csrf";
import { after } from "./timers";

export interface S2sStatus {
	available: boolean;
	talkback: string;
	configured: boolean;
	enabled: boolean;
	model: string;
	eligible: boolean;
	unavailableReason?: string;
}

export type ProbeResult =
	| { kind: "status"; status: S2sStatus }
	| { kind: "unreachable" };

export async function probeS2S(): Promise<ProbeResult> {
	try {
		const tok = csrfToken();
		const res = await fetch("/api/voice/s2s/status", {
			headers: tok ? { "X-SigmaShake-Token": tok } : {},
			credentials: "same-origin",
		});
		if (!res.ok) return { kind: "unreachable" };
		const j = (await res.json()) as Partial<S2sStatus>;
		return {
			kind: "status",
			status: {
				available: j.available === true,
				talkback: typeof j.talkback === "string" ? j.talkback : "command",
				configured: j.configured === true,
				enabled: j.enabled === true,
				model: typeof j.model === "string" ? j.model : "",
				eligible: j.eligible === true,
				...(typeof j.unavailableReason === "string"
					? { unavailableReason: j.unavailableReason }
					: {}),
			},
		};
	} catch {
		return { kind: "unreachable" };
	}
}

const MIC_SAMPLE_RATE = 16_000;
const AGENT_SAMPLE_RATE = 24_000;
const MIC_FRAME_SAMPLES = 1024;
const READY_FRAME_TIMEOUT_MS = 15_000;

const WORKLET_SOURCE = `
class SsgMicProcessor extends AudioWorkletProcessor {
  constructor(options) {
    super();
    const opt = (options && options.processorOptions) || {};
    this._targetRate = opt.targetRate || 16000;
    this._frameSamples = opt.frameSamples || 1024;
    this._ratio = sampleRate / this._targetRate;
    this._pos = 0;
    this._out = new Float32Array(this._frameSamples);
    this._outLen = 0;
  }
  process(inputs) {
    const input = inputs[0];
    if (!input || input.length === 0) return true;
    const ch = input[0];
    if (!ch || ch.length === 0) return true;
    while (this._pos < ch.length) {
      const i = Math.floor(this._pos);
      const frac = this._pos - i;
      const a = ch[i] || 0;
      const b = i + 1 < ch.length ? ch[i + 1] : a;
      this._out[this._outLen++] = a + (b - a) * frac;
      if (this._outLen >= this._frameSamples) {
        this.port.postMessage(this._out.slice(0, this._frameSamples));
        this._outLen = 0;
      }
      this._pos += this._ratio;
    }
    this._pos -= ch.length;
    return true;
  }
}
registerProcessor("ssg-mic-processor", SsgMicProcessor);
`;

export type S2sPhase =
	| "connecting"
	| "warming"
	| "listening"
	| "thinking"
	| "speaking"
	| "rotating"
	| "closed";

export interface S2sCallbacks {
	onUserTranscript?: (text: string) => void;
	onAgentTranscript?: (text: string) => void;
	onPhase?: (phase: S2sPhase) => void;
	onError?: (message: string, fatal: boolean) => void;
	onClose?: () => void;
}

export type S2sOwner = "navigator" | "persona";

interface S2sClaim {
	readonly owner: S2sOwner;
}

let activeClaim: S2sClaim | null = null;

export function claimS2S(owner: S2sOwner): (() => void) | null {
	if (activeClaim !== null) return null;
	const claim: S2sClaim = {owner};
	activeClaim = claim;
	return () => {
		if (activeClaim === claim) activeClaim = null;
	};
}

export function currentS2SOwner(): S2sOwner | null {
	return activeClaim?.owner ?? null;
}

function ignoreErrors(fn: () => void): void {
	try {
		fn();
	} catch {
	}
}

function createS2sSocket(reject: (err: Error) => void): WebSocket | null {
	const tok = csrfToken();
	const proto = location.protocol === "https:" ? "wss:" : "ws:";
	const qs = tok ? `?token=${encodeURIComponent(tok)}` : "";
	let ws: WebSocket;
	try {
		ws = new WebSocket(`${proto}//${location.host}/api/voice/s2s${qs}`);
	} catch (e) {
		reject(e instanceof Error ? e : new Error("ws_construct_failed"));
		return null;
	}
	ws.binaryType = "arraybuffer";
	return ws;
}

interface ReadyGate {
	isSettled(): boolean;
	resolve(): void;
	reject(err: Error): void;
}

function createReadyGate(
	ws: WebSocket,
	resolve: () => void,
	reject: (err: Error) => void,
): ReadyGate {
	let settled = false;
	const cancelReadyTimer = after(READY_FRAME_TIMEOUT_MS, () => {
		if (settled) return;
		settled = true;
		ignoreErrors(() => ws.close());
		reject(new Error("ready_timeout"));
	});

	return {
		isSettled: () => settled,
		resolve() {
			if (settled) return;
			settled = true;
			cancelReadyTimer();
			resolve();
		},
		reject(err: Error) {
			if (settled) return;
			settled = true;
			cancelReadyTimer();
			reject(err);
		},
	};
}

interface ControlFrame {
	type?: string;
	text?: string;
	phase?: string;
	code?: string;
	reason?: string;
}

function parseControlFrame(data: string): ControlFrame | null {
	try {
		return JSON.parse(data) as ControlFrame;
	} catch {
		return null;
	}
}

export class S2sSession {
	private ws: WebSocket | null = null;
	private mediaStream: MediaStream | null = null;
	private captureCtx: AudioContext | null = null;
	private workletNode: AudioWorkletNode | null = null;
	private scriptNode: ScriptProcessorNode | null = null;
	private sourceNode: MediaStreamAudioSourceNode | null = null;
	private workletBlobUrl: string | null = null;

	private playbackCtx: AudioContext | null = null;
	private playHead = 0;

	private closed = false;
	private readonly cb: S2sCallbacks;

	constructor(callbacks: S2sCallbacks = {}) {
		this.cb = callbacks;
	}

	async open(): Promise<void> {
		this.emitPhase("connecting");

		let stream: MediaStream;
		try {
			stream = await navigator.mediaDevices.getUserMedia({ audio: true });
		} catch (e) {
			this.teardown();
			throw new Error(
				e instanceof DOMException && e.name === "NotAllowedError"
					? "mic_permission_denied"
					: "mic_unavailable",
			);
		}
		if (this.closed) {
			for (const t of stream.getTracks()) t.stop();
			throw new Error("closed");
		}
		this.mediaStream = stream;

		try {
			await this.openSocket();
		} catch (e) {
			this.teardown();
			throw e instanceof Error ? e : new Error(String(e));
		}
		if (this.closed) {
			this.teardown();
			throw new Error("closed");
		}

		await this.startCapture();
		this.ensurePlaybackContext();
		this.emitPhase("listening");
	}

	private openSocket(): Promise<void> {
		return new Promise<void>((resolve, reject) => {
			const ws = createS2sSocket(reject);
			if (!ws) return;
			this.ws = ws;
			this.bindSocket(ws, createReadyGate(ws, resolve, reject));
		});
	}

	private bindSocket(ws: WebSocket, gate: ReadyGate): void {
		ws.onopen = () => {
		};
		ws.onerror = () => {
			if (!gate.isSettled()) {
				gate.reject(new Error("ws_open_failed"));
				return;
			}
			this.emitError("transport_error", true);
		};
		ws.onclose = () => {
			if (!gate.isSettled()) {
				gate.reject(new Error("ws_closed"));
				return;
			}
			this.handleClosed();
		};
		ws.onmessage = (ev: MessageEvent) => {
			if (!gate.isSettled()) {
				this.handleFirstFrame(
					ev,
					() => gate.resolve(),
					(err) => gate.reject(err),
				);
				return;
			}
			this.onMessage(ev);
		};
	}

	private handleFirstFrame(
		ev: MessageEvent,
		resolveOpen: () => void,
		rejectOpen: (err: Error) => void,
	): void {
		const data = ev.data;
		if (typeof data !== "string") return;
		let msg: { type?: string; code?: string; phase?: string };
		try {
			msg = JSON.parse(data);
		} catch {
			return;
		}
		if (msg.type === "ready") {
			resolveOpen();
			return;
		}
		if (msg.type === "error") {
			rejectOpen(new Error(msg.code || "upstream_error"));
			return;
		}
		if (msg.type === "phase") {
			this.emitPhase(normalizePhase(msg.phase));
		}
	}

	private onMessage(ev: MessageEvent): void {
		const data = ev.data;
		if (data instanceof ArrayBuffer) {
			this.enqueueAgentAudio(data);
			return;
		}
		if (typeof data !== "string") return;
		const msg = parseControlFrame(data);
		if (!msg) return;
		this.handleControlFrame(msg);
	}

	private handleControlFrame(msg: ControlFrame): void {
		switch (msg.type) {
			case "user_transcript":
			case "agent_transcript":
				this.handleTranscript(msg);
				break;
			case "phase":
				this.emitPhase(normalizePhase(msg.phase));
				break;
			case "error":
			case "unavailable":
				this.handleFailureFrame(msg);
				break;
		}
	}

	private handleTranscript(msg: ControlFrame): void {
		if (!msg.text) return;
		if (msg.type === "user_transcript") this.cb.onUserTranscript?.(msg.text);
		else this.cb.onAgentTranscript?.(msg.text);
	}

	private handleFailureFrame(msg: ControlFrame): void {
		if (msg.type === "error") {
			this.emitError(msg.code || "upstream_error", true);
			return;
		}
		this.emitError(msg.reason || "unavailable", true);
	}

	private async startCapture(): Promise<void> {
		const Ctor: typeof AudioContext | undefined =
			window.AudioContext ??
			(window as unknown as { webkitAudioContext?: typeof AudioContext })
				.webkitAudioContext;
		if (!Ctor || !this.mediaStream) {
			throw new Error("audio_unavailable");
		}
		const ctx = new Ctor();
		this.captureCtx = ctx;
		try {
			await ctx.resume();
		} catch {
		}
		const source = ctx.createMediaStreamSource(this.mediaStream);
		this.sourceNode = source;

		const useWorklet = await this.tryWorkletCapture(ctx, source);
		if (!useWorklet) this.scriptProcessorCapture(ctx, source);
	}

	private async tryWorkletCapture(
		ctx: AudioContext,
		source: MediaStreamAudioSourceNode,
	): Promise<boolean> {
		if (!ctx.audioWorklet) return false;
		try {
			const blob = new Blob([WORKLET_SOURCE], { type: "application/javascript" });
			const url = URL.createObjectURL(blob);
			this.workletBlobUrl = url;
			await ctx.audioWorklet.addModule(url);
			const node = new AudioWorkletNode(ctx, "ssg-mic-processor", {
				numberOfInputs: 1,
				numberOfOutputs: 0,
				processorOptions: {
					targetRate: MIC_SAMPLE_RATE,
					frameSamples: MIC_FRAME_SAMPLES,
				},
			});
			node.port.onmessage = (ev: MessageEvent) => {
				const f32 = ev.data as Float32Array;
				if (f32 && f32.length > 0) this.sendAudioFrame(f32);
			};
			source.connect(node);
			this.workletNode = node;
			return true;
		} catch {
			if (this.workletBlobUrl) {
				URL.revokeObjectURL(this.workletBlobUrl);
				this.workletBlobUrl = null;
			}
			return false;
		}
	}

	private scriptProcessorCapture(
		ctx: AudioContext,
		source: MediaStreamAudioSourceNode,
	): void {
		const bufferSize = 4096;
		const node = ctx.createScriptProcessor(bufferSize, 1, 1);
		const ratio = ctx.sampleRate / MIC_SAMPLE_RATE;
		node.onaudioprocess = (e: AudioProcessingEvent) => {
			const input = e.inputBuffer.getChannelData(0);
			const outLen = Math.floor(input.length / ratio);
			if (outLen <= 0) return;
			const out = new Float32Array(outLen);
			for (let i = 0; i < outLen; i++) {
				const srcPos = i * ratio;
				const j = Math.floor(srcPos);
				const frac = srcPos - j;
				const a = input[j] ?? 0;
				const b = input[j + 1] ?? a;
				out[i] = a + (b - a) * frac;
			}
			this.sendAudioFrame(out);
		};
		source.connect(node);
		const sink = ctx.createGain();
		sink.gain.value = 0;
		node.connect(sink);
		sink.connect(ctx.destination);
		this.scriptNode = node;
	}

	private sendAudioFrame(f32: Float32Array): void {
		const ws = this.ws;
		if (!ws || ws.readyState !== WebSocket.OPEN) return;
		const buf = new ArrayBuffer(f32.length * 4);
		new Float32Array(buf).set(f32);
		try {
			ws.send(buf);
		} catch {
		}
	}

	private ensurePlaybackContext(): void {
		if (this.playbackCtx) return;
		const Ctor: typeof AudioContext | undefined =
			window.AudioContext ??
			(window as unknown as { webkitAudioContext?: typeof AudioContext })
				.webkitAudioContext;
		if (!Ctor) return;
		const ctx = new Ctor();
		this.playbackCtx = ctx;
		void ctx.resume().catch(() => {});
		this.playHead = ctx.currentTime;
	}

	private enqueueAgentAudio(data: ArrayBuffer): void {
		this.ensurePlaybackContext();
		const ctx = this.playbackCtx;
		if (!ctx || data.byteLength < 4) return;
		const sampleCount = Math.floor(data.byteLength / 4);
		const samples = new Float32Array(data, 0, sampleCount);
		const audioBuffer = ctx.createBuffer(1, sampleCount, AGENT_SAMPLE_RATE);
		audioBuffer.getChannelData(0).set(samples);
		const src = ctx.createBufferSource();
		src.buffer = audioBuffer;
		src.connect(ctx.destination);
		const now = ctx.currentTime;
		const startAt = this.playHead < now ? now : this.playHead;
		try {
			src.start(startAt);
		} catch {
			return;
		}
		this.playHead = startAt + audioBuffer.duration;
	}

	commit(): void {
		this.sendControl({ type: "commit" });
	}

	requestResponse(): void {
		this.sendControl({ type: "response" });
	}

	ping(): void {
		this.sendControl({ type: "ping" });
	}

	private sendControl(msg: Record<string, unknown>): void {
		const ws = this.ws;
		if (!ws || ws.readyState !== WebSocket.OPEN) return;
		try {
			ws.send(JSON.stringify(msg));
		} catch {
		}
	}

	close(): void {
		if (this.closed) return;
		this.teardown();
		this.emitPhase("closed");
		this.cb.onClose?.();
	}

	private teardown(): void {
		this.closed = true;
		this.releaseCapture();
		this.stopMic();
		this.closeAudioContexts();
		this.closeSocket();
	}

	private releaseCapture(): void {
		const { workletNode, scriptNode, sourceNode } = this;
		ignoreErrors(() => workletNode?.port.close?.());
		ignoreErrors(() => workletNode?.disconnect());
		ignoreErrors(() => {
			if (scriptNode) scriptNode.onaudioprocess = null;
			scriptNode?.disconnect();
		});
		ignoreErrors(() => sourceNode?.disconnect());
		this.workletNode = null;
		this.scriptNode = null;
		this.sourceNode = null;
		const blobUrl = this.workletBlobUrl;
		if (blobUrl) {
			ignoreErrors(() => URL.revokeObjectURL(blobUrl));
			this.workletBlobUrl = null;
		}
	}

	private stopMic(): void {
		const stream = this.mediaStream;
		if (!stream) return;
		for (const t of stream.getTracks()) ignoreErrors(() => t.stop());
		this.mediaStream = null;
	}

	private closeAudioContexts(): void {
		if (this.captureCtx) {
			void this.captureCtx.close().catch(() => {});
			this.captureCtx = null;
		}
		if (this.playbackCtx) {
			void this.playbackCtx.close().catch(() => {});
			this.playbackCtx = null;
		}
	}

	private closeSocket(): void {
		const ws = this.ws;
		this.ws = null;
		if (!ws) return;
		ws.onopen = null;
		ws.onmessage = null;
		ws.onerror = null;
		ws.onclose = null;
		ignoreErrors(() => ws.close());
	}

	private handleClosed(): void {
		if (this.closed) return;
		this.teardown();
		this.emitPhase("closed");
		this.cb.onClose?.();
	}

	private emitPhase(phase: S2sPhase): void {
		this.cb.onPhase?.(phase);
	}

	private emitError(message: string, fatal: boolean): void {
		this.cb.onError?.(message, fatal);
	}
}

export function normalizePhase(phase: string | undefined): S2sPhase {
	switch (phase) {
		case "listening":
			return "listening";
		case "thinking":
			return "thinking";
		case "speaking":
			return "speaking";
		case "rotating":
			return "rotating";
		case "warming":
			return "warming";
		default:
			return "listening";
	}
}
