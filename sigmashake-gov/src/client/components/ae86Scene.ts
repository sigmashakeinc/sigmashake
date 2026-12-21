import {
	ACESFilmicToneMapping,
	AdditiveBlending,
	Box3,
	ConeGeometry,
	DirectionalLight,
	Float32BufferAttribute,
	Group,
	HemisphereLight,
	InstancedBufferAttribute,
	InstancedBufferGeometry,
	LinearFilter,
	Material,
	Matrix4,
	Mesh,
	MeshBasicMaterial,
	MeshStandardMaterial,
	Object3D,
	OrthographicCamera,
	PMREMGenerator,
	Quaternion,
	Scene,
	ShaderMaterial,
	SRGBColorSpace,
	Texture,
	TextureLoader,
	Vector2,
	Vector3,
	WebGLRenderer,
	type WebGLRendererParameters,
} from "three";
import {RoomEnvironment} from "three/addons/environments/RoomEnvironment.js";
import {GLTFLoader} from "three/addons/loaders/GLTFLoader.js";
import metaJson from "../assets/ae86/ae86-meta.json";
import timingJson from "../assets/ae86/ae86-ramp.timing.json";
import {
	createRunAudio,
	followMute,
	followVolume,
	logOnce,
	type MuteSubscribe,
	type RunAudio,
	type VolumeSubscribe,
} from "./ae86Audio";
import {
	MAX_SMOKE_PARTICLES,
	mulberry32,
	parseRampTiming,
	rampEmitters,
	rampPose,
	scaleTiming,
	SMOKE_DRAG,
	SMOKE_PUFF_FRAME,
	type Ae86Meta,
	type RampEmitters,
	type RampPose,
	type RampTiming,
	type Vec3,
} from "./ae86PushRunModel";

export interface Ae86AssetUrls {
	readonly glb: string;
	readonly smoke: string;
	readonly rampSound: string;
}

export interface Ae86RunOptions {
	readonly host: HTMLElement;
	readonly cssWidth: number;
	readonly cssHeight: number;
	readonly urls: Ae86AssetUrls;
	readonly muted: boolean;
	readonly subscribeMuted?: MuteSubscribe;
	readonly volume: number;
	readonly subscribeVolume?: VolumeSubscribe;
	readonly signal: AbortSignal;
	readonly seams?: Ae86SceneSeams;
}

export interface Ae86SceneSeams {
	readonly createWebGL?: (params: WebGLRendererParameters) => WebGLRenderer;
	readonly createEnvironment?: (
		renderer: WebGLRenderer,
		scene: Scene,
		undo: Array<() => void>,
	) => Texture;
	readonly loadTexture?: (url: string) => Promise<Texture>;
	readonly timingJson?: unknown;
	readonly createAudio?: (
		url: string,
		muted: boolean,
		volume: number,
	) => Promise<RunAudio | null>;
}

const glbCache = new Map<string, ArrayBuffer>();

const AE86_META: Ae86Meta = metaJson;

const RAMP_TIMING: RampTiming | null = parseRampTiming(timingJson);

async function loadGlbBytes(url: string): Promise<ArrayBuffer | null> {
	const hit = glbCache.get(url);
	if (hit !== undefined) return hit;
	try {
		const res = await fetch(url);
		if (!res.ok) throw new Error(`HTTP ${res.status}`);
		const bytes = await res.arrayBuffer();
		glbCache.set(url, bytes);
		return bytes;
	} catch (err) {
		logOnce("glb", "The car model did not load. The run is skipped.", err);
		return null;
	}
}

function loadTextureDefault(url: string): Promise<Texture> {
	return new TextureLoader().loadAsync(url);
}

async function loadSmokeAtlas(
	url: string,
	load: (url: string) => Promise<Texture>,
): Promise<Texture | null> {
	try {
		const tex = await load(url);
		tex.generateMipmaps = false;
		tex.minFilter = LinearFilter;
		tex.magFilter = LinearFilter;
		return tex;
	} catch (err) {
		logOnce("smoke", "The smoke atlas did not load. A plain puff replaces it.", err);
		return null;
	}
}

function disposeMaterial(material: Material): void {
	for (const value of Object.values(material)) {
		if (value instanceof Texture) value.dispose();
	}
	material.dispose();
}

function disposeTree(root: Object3D): void {
	root.traverse((o) => {
		if (!(o instanceof Mesh)) return;
		o.geometry.dispose();
		const m = o.material as Material | Material[];
		if (Array.isArray(m)) m.forEach(disposeMaterial);
		else disposeMaterial(m);
	});
}

const SMOKE_VERT = `
attribute vec3 aPos;
attribute vec2 aVel;
attribute vec4 aInfo;
attribute vec4 aColor;
uniform float uTime;
uniform float uGrowth;
varying vec2 vUv;
varying float vOpacity;
varying vec4 vColor;
void main() {
	float age = uTime - aInfo.x;
	float frac = age / aInfo.y;
	vUv = position.xy + 0.5;
	vColor = aColor;
	if (age < 0.0 || frac > 1.0) {
		vOpacity = 0.0;
		gl_Position = vec4(2.0, 2.0, 2.0, 1.0);
		return;
	}
	float travel = (1.0 - exp(-${SMOKE_DRAG.toFixed(3)} * age)) / ${SMOKE_DRAG.toFixed(3)};
	vec3 p = aPos + vec3(aVel * travel, 0.0);
	float grow = 1.0 - (1.0 - frac) * (1.0 - frac);
	float sizePx = aInfo.w * (0.8 + 0.4 * aInfo.z) * (1.0 + (uGrowth - 1.0) * grow);
	float roll = fract(aInfo.z * 91.7) * 6.2831853 + age * (fract(aInfo.z * 37.1) - 0.5) * 0.9;
	float c = cos(roll);
	float s = sin(roll);
	vec2 q = vec2(position.x * c - position.y * s, position.x * s + position.y * c) * sizePx;
	vec4 mv = modelViewMatrix * vec4(p, 1.0);
	mv.xy += q;
	vOpacity = smoothstep(0.0, 0.08, frac) * (1.0 - smoothstep(0.35, 1.0, frac));
	gl_Position = projectionMatrix * mv;
}
`;

const SMOKE_FRAG = `
uniform sampler2D uAtlas;
uniform float uHasAtlas;
uniform vec2 uGrid;
uniform float uFrame;
uniform vec3 uCrop;
varying vec2 vUv;
varying float vOpacity;
varying vec4 vColor;
float bulb(vec2 uv) {
	float col = mod(uFrame, uGrid.x);
	float row = floor(uFrame / uGrid.x);
	vec2 cuv = uCrop.xy + (uv - 0.5) * 2.0 * uCrop.z;
	return texture2D(uAtlas, vec2((col + cuv.x) / uGrid.x, 1.0 - (row + cuv.y) / uGrid.y)).a;
}
void main() {
	if (vOpacity <= 0.001) discard;
	vec2 pc = vUv - 0.5;
	float r = length(pc) * 2.0;
	if (r >= 1.0) discard;
	float soft = 1.0 - smoothstep(0.15, 1.0, r);
	soft *= soft;
	float a = soft;
	if (uHasAtlas > 0.5) {
		float d = 0.035;
		float lump = 0.4 * bulb(vUv) + 0.15 * (bulb(vUv + vec2(d, 0.0)) + bulb(vUv - vec2(d, 0.0))
			+ bulb(vUv + vec2(0.0, d)) + bulb(vUv - vec2(0.0, d)));
		a = soft * (0.45 + 0.55 * lump);
	}
	gl_FragColor = vec4(vColor.rgb, a * vOpacity * vColor.a);
}
`;

const SHINY_ENV_GAIN: Readonly<Record<string, number>> = {
	ae86_paint: 0.5,
	ae86_paint_black: 0.5,
	ae86_glass: 1.4,
};

const SMOKE_GROWTH = 3.0;
const SMOKE_BULB_CROP = [0.3, 0.5, 0.2] as const;
const MAX_SPAWN_PER_FRAME = 40;
const MAX_EMIT_STEP_S = 0.1;

const CAR_LENGTH_SHARE = 0.1;
const CAR_LENGTH_MIN_PX = 110;
const CAR_LENGTH_MAX_PX = 240;
const SQUASH_SHARE = 0.12;
const MAX_PIXEL_RATIO = 1.5;
const CAMERA_DISTANCE_PX = 1000;
const CAMERA_FAR_PX = 3000;

export function carLengthPx(viewWidthPx: number): number {
	return Math.min(
		CAR_LENGTH_MAX_PX,
		Math.max(CAR_LENGTH_MIN_PX, CAR_LENGTH_SHARE * viewWidthPx),
	);
}

const basisRight = new Vector3();
const basisUp = new Vector3();
const basisBack = new Vector3();
const basisMatrix = new Matrix4();

export function orientCar(target: Quaternion, forward: Vec3, up: Vec3): Quaternion {
	basisUp.set(up.x, up.y, up.z);
	basisBack.set(-forward.x, -forward.y, -forward.z);
	basisRight.set(forward.x, forward.y, forward.z).cross(basisUp);
	basisMatrix.makeBasis(basisRight, basisUp, basisBack);
	return target.setFromRotationMatrix(basisMatrix);
}

interface LiveFollow {
	follow(audio: RunAudio): void;
	untrack(): void;
	release(): void;
}

function createLiveFollow(opts: Ae86RunOptions): LiveFollow {
	let unfollowMute: () => void = () => undefined;
	let unfollowVolume: () => void = () => undefined;
	let mutedNow = opts.muted;
	let volumeNow = opts.volume;
	const untrackMute = opts.subscribeMuted?.((m) => {
		mutedNow = m;
	});
	const untrackVolume = opts.subscribeVolume?.((v) => {
		volumeNow = v;
	});
	return {
		follow(audio) {
			unfollowMute = followMute(audio, mutedNow, opts.subscribeMuted);
			unfollowVolume = followVolume(audio, volumeNow, opts.subscribeVolume);
		},
		untrack() {
			untrackMute?.();
			untrackVolume?.();
		},
		release() {
			unfollowMute();
			unfollowVolume();
		},
	};
}

function resolveTiming(opts: Ae86RunOptions): RampTiming | null {
	const json = opts.seams?.timingJson;
	return json === undefined ? RAMP_TIMING : parseRampTiming(json);
}

interface RunParts {
	readonly glb: ArrayBuffer | null;
	readonly atlas: Texture | null;
	readonly audio: RunAudio | null;
}

async function loadRunParts(opts: Ae86RunOptions): Promise<RunParts> {
	const {urls} = opts;
	const [glb, atlas, audio] = await Promise.all([
		loadGlbBytes(urls.glb),
		loadSmokeAtlas(urls.smoke, opts.seams?.loadTexture ?? loadTextureDefault),
		(opts.seams?.createAudio ?? createRunAudio)(urls.rampSound, opts.muted, opts.volume),
	]);
	return {glb, atlas, audio};
}

function settleAudio(audio: RunAudio | null, completed: boolean, live: LiveFollow): void {
	if (audio === null) {
		live.release();
	} else if (completed) {
		audio.end(live.release);
	} else {
		live.release();
		audio.stop();
	}
}

export async function playAe86Run(opts: Ae86RunOptions): Promise<void> {
	const timing = resolveTiming(opts);
	if (timing === null) {
		logOnce("timing", "The ramp timing file is not valid. The run is skipped.");
		return;
	}
	let audio: RunAudio | null = null;
	let completed = false;
	const live = createLiveFollow(opts);
	try {
		const parts = await loadRunParts(opts);
		audio = parts.audio;
		if (audio !== null) {
			live.follow(audio);
		}
		if (opts.signal.aborted || parts.glb === null) {
			parts.atlas?.dispose();
			return;
		}
		completed = await renderRun(opts, timing, parts.glb, parts.atlas, audio);
	} catch (err) {
		logOnce("run", "The AE86 push run failed.", err);
	} finally {
		live.untrack();
		settleAudio(audio, completed, live);
	}
}

function createCanvas(host: HTMLElement): HTMLCanvasElement {
	const canvas = document.createElement("canvas");
	canvas.setAttribute("aria-hidden", "true");
	canvas.style.display = "block";
	canvas.style.width = "100%";
	canvas.style.height = "100%";
	host.appendChild(canvas);
	return canvas;
}

function createRenderer(
	canvas: HTMLCanvasElement,
	cssWidth: number,
	cssHeight: number,
	undo: Array<() => void>,
	make: (params: WebGLRendererParameters) => WebGLRenderer,
): WebGLRenderer {
	const renderer = make({canvas, alpha: true, antialias: true});
	undo.push(() => {
		renderer.dispose();
		renderer.forceContextLoss();
	});
	renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, MAX_PIXEL_RATIO));
	renderer.setSize(cssWidth, cssHeight, false);
	renderer.setClearColor(0x000000, 0);
	renderer.outputColorSpace = SRGBColorSpace;
	renderer.toneMapping = ACESFilmicToneMapping;
	renderer.toneMappingExposure = 0.32;
	return renderer;
}

function addEnvironment(
	renderer: WebGLRenderer,
	scene: Scene,
	undo: Array<() => void>,
): Texture {
	const room = new RoomEnvironment();
	const pmrem = new PMREMGenerator(renderer);
	const envTarget = pmrem.fromScene(room, 0.04);
	scene.environment = envTarget.texture;
	scene.environmentIntensity = 0.6;
	undo.push(() => {
		envTarget.dispose();
		pmrem.dispose();
		room.dispose();
	});
	return envTarget.texture;
}

function addLights(scene: Scene): void {
	scene.add(new HemisphereLight(0xdfe8ff, 0x2a2a30, 0.2));
	const key = new DirectionalLight(0xffffff, 0.9);
	key.position.set(-300, 600, 800);
	scene.add(key);
	const fill = new DirectionalLight(0xbcd0ff, 0.45);
	fill.position.set(300, -500, 600);
	scene.add(fill);
}

function createCamera(w: number, h: number): OrthographicCamera {
	const camera = new OrthographicCamera(0, w, h, 0, 1, CAMERA_FAR_PX);
	camera.position.set(0, 0, CAMERA_DISTANCE_PX);
	return camera;
}

function resizeCamera(camera: OrthographicCamera, w: number, h: number): void {
	camera.right = w;
	camera.top = h;
	camera.updateProjectionMatrix();
}

async function parseCar(glbBytes: ArrayBuffer): Promise<Group> {
	const loader = new GLTFLoader();
	loader.register((parser) => ({
		name: "ae86-img-texture-loader",
		beforeRoot: () => {
			parser.textureLoader = new TextureLoader(parser.options.manager);
			return null;
		},
	}));
	const gltf = await loader.parseAsync(glbBytes, "");
	return gltf.scene;
}

function tuneMaterial(m: Material, envMap: Texture): void {
	const gain = SHINY_ENV_GAIN[m.name];
	if (gain === undefined || !(m instanceof MeshStandardMaterial)) return;
	m.envMap = envMap;
	m.envMapIntensity = gain;
}

function tuneCarMesh(o: Object3D, envMap: Texture): void {
	if (!(o instanceof Mesh)) return;
	o.frustumCulled = false;
	const mats: Material[] = Array.isArray(o.material) ? o.material : [o.material];
	for (const m of mats) tuneMaterial(m, envMap);
}

function findWheelObjects(model: Object3D): Object3D[] {
	return AE86_META.wheelNodes
		.map((name) => model.getObjectByName(name))
		.filter((o): o is Object3D => o !== undefined);
}

function createFlameGeometry(): ConeGeometry {
	const cone = new ConeGeometry(1, 1, 16, 1, true);
	cone.rotateX(Math.PI);
	cone.translate(0, -0.5, 0);
	return cone;
}

function createFlameMaterial(): MeshBasicMaterial {
	return new MeshBasicMaterial({
		color: 0xffa646,
		transparent: true,
		opacity: 0,
		blending: AdditiveBlending,
		depthWrite: false,
		toneMapped: false,
	});
}

const NOZZLE_SHARE = 0.28;
const FLAME_LENGTH_SHARE = 0.32;
const FLAME_RADIUS_SHARE = 0.06;
const FLICKER_SHARE = 0.15;
const FLICKER_RAD_S = 70;

class CarRig {
	readonly root = new Group();
	lengthPx = 0;
	heightPx = 0;
	private wheelRadiusPx = 1;
	private readonly body = new Group();
	private readonly scaler = new Group();
	private readonly flames: ReadonlyArray<{mesh: Mesh; side: number}>;
	private readonly wheelObjs: readonly Object3D[];
	private readonly native: Vector3;

	constructor(
		model: Group,
		envMap: Texture,
		flameGeometry: ConeGeometry,
		private readonly flameMaterial: MeshBasicMaterial,
	) {
		const box = new Box3().setFromObject(model);
		this.native = box.getSize(new Vector3());
		model.position.copy(box.getCenter(new Vector3())).negate();
		model.traverse((o) => tuneCarMesh(o, envMap));
		this.wheelObjs = findWheelObjects(model);
		this.scaler.add(model);
		this.body.add(this.scaler);
		this.root.add(this.body);
		this.flames = [-1, 1].map((side) => {
			const mesh = new Mesh(flameGeometry, flameMaterial);
			mesh.visible = false;
			mesh.frustumCulled = false;
			this.root.add(mesh);
			return {mesh, side};
		});
	}

	setLength(lengthPx: number): {lengthPx: number; heightPx: number} {
		const fit = lengthPx / this.native.z;
		this.scaler.scale.setScalar(fit);
		this.lengthPx = lengthPx;
		this.heightPx = this.native.y * fit;
		this.wheelRadiusPx = (AE86_META.wheels[0]?.radius ?? 0.3) * fit;
		return {lengthPx, heightPx: this.heightPx};
	}

	apply(pose: RampPose, tS: number, dtS: number): void {
		const {root, body, flames} = this;
		root.visible = pose.visible;
		root.position.set(pose.x, pose.y, 0);
		orientCar(root.quaternion, pose.forward, pose.up);
		const sy = 1 - SQUASH_SHARE * pose.squash;
		body.scale.y = sy;
		body.position.y = -(this.heightPx / 2) * (1 - sy);
		if (pose.onSurface) {
			const delta = (pose.speedPx * dtS) / this.wheelRadiusPx;
			for (const w of this.wheelObjs) w.rotateX(-delta);
		}
		const flicker = 1 + FLICKER_SHARE * Math.sin(tS * FLICKER_RAD_S);
		const len = this.lengthPx * FLAME_LENGTH_SHARE * pose.boost * flicker;
		const radius = this.lengthPx * FLAME_RADIUS_SHARE;
		for (const {mesh, side} of flames) {
			mesh.visible = pose.boost > 0.01;
			mesh.position.set(0, -this.heightPx / 2, side * NOZZLE_SHARE * this.lengthPx);
			mesh.scale.set(radius, Math.max(len, 0.001), radius);
		}
		this.flameMaterial.opacity = 0.9 * pose.boost;
	}
}

interface Puff {
	readonly x: number;
	readonly y: number;
	readonly vx: number;
	readonly vy: number;
	readonly lifeS: number;
	readonly sizePx: number;
	readonly seed: number;
	readonly color: readonly [number, number, number, number];
}

const TIRE_COLOR = [0.97, 0.97, 0.97, 0.28] as const;
const BOOSTER_COLOR = [1.0, 0.62, 0.28, 0.55] as const;
const DUST_COLOR = [0.82, 0.74, 0.62, 0.26] as const;

function createSmokeMaterial(atlas: Texture | null): ShaderMaterial {
	return new ShaderMaterial({
		vertexShader: SMOKE_VERT,
		fragmentShader: SMOKE_FRAG,
		transparent: true,
		depthWrite: false,
		depthTest: true,
		uniforms: {
			uTime: {value: 0},
			uGrowth: {value: SMOKE_GROWTH},
			uAtlas: {value: atlas},
			uHasAtlas: {value: atlas !== null ? 1 : 0},
			uGrid: {value: new Vector2(AE86_META.smoke.cols, AE86_META.smoke.rows)},
			uFrame: {value: SMOKE_PUFF_FRAME},
			uCrop: {value: new Vector3(...SMOKE_BULB_CROP)},
		},
	});
}

class SmokePool {
	readonly mesh: Mesh;
	private head = 0;
	private live = 0;
	private dirty = false;
	private readonly geometry = new InstancedBufferGeometry();
	private readonly pos = new Float32Array(MAX_SMOKE_PARTICLES * 3);
	private readonly vel = new Float32Array(MAX_SMOKE_PARTICLES * 2);
	private readonly info = new Float32Array(MAX_SMOKE_PARTICLES * 4);
	private readonly color = new Float32Array(MAX_SMOKE_PARTICLES * 4);
	private readonly attrs: InstancedBufferAttribute[];

	constructor(material: ShaderMaterial) {
		const g = this.geometry;
		g.setAttribute(
			"position",
			new Float32BufferAttribute([-0.5, -0.5, 0, 0.5, -0.5, 0, -0.5, 0.5, 0, 0.5, 0.5, 0], 3),
		);
		g.setIndex([0, 1, 2, 2, 1, 3]);
		g.instanceCount = 0;
		const named: Array<[string, Float32Array, number]> = [
			["aPos", this.pos, 3],
			["aVel", this.vel, 2],
			["aInfo", this.info, 4],
			["aColor", this.color, 4],
		];
		this.attrs = named.map(([name, data, size]) => {
			const attr = new InstancedBufferAttribute(data, size);
			g.setAttribute(name, attr);
			return attr;
		});
		this.mesh = new Mesh(g, material);
		this.mesh.frustumCulled = false;
		this.mesh.renderOrder = 2;
	}

	spawn(p: Puff, birthS: number, z: number): void {
		const i = this.head;
		this.head = (i + 1) % MAX_SMOKE_PARTICLES;
		this.live = Math.min(this.live + 1, MAX_SMOKE_PARTICLES);
		this.pos.set([p.x, p.y, z], i * 3);
		this.vel.set([p.vx, p.vy], i * 2);
		this.info.set([birthS, p.lifeS, p.seed, p.sizePx], i * 4);
		this.color.set(p.color, i * 4);
		this.dirty = true;
	}

	flush(): void {
		this.geometry.instanceCount = this.live;
		if (!this.dirty) return;
		for (const a of this.attrs) a.needsUpdate = true;
		this.dirty = false;
	}
}

class Emitter {
	private carry = 0;

	count(ratePerS: number, dtS: number): number {
		this.carry += Math.max(0, ratePerS) * dtS;
		const n = Math.min(Math.floor(this.carry), MAX_SPAWN_PER_FRAME);
		this.carry = n === MAX_SPAWN_PER_FRAME ? 0 : this.carry - n;
		return n;
	}
}

class RunParticles {
	private readonly rand = mulberry32(0xae86);
	private readonly tire = new Emitter();
	private readonly booster = new Emitter();
	private readonly dust = new Emitter();
	private nozzle = 0;

	constructor(readonly pool: SmokePool) {}

	emit(tS: number, dtS: number, pose: RampPose, rates: RampEmitters, car: CarRig): void {
		const r = this.rand;
		const len = car.lengthPx;
		const z = -0.3 * len;
		const {forward: f, up: u} = pose;
		const baseX = pose.x - u.x * (car.heightPx / 2);
		const baseY = pose.y - u.y * (car.heightPx / 2);
		const speed = Math.min(Math.abs(pose.speedPx), 600);
		for (let n = this.tire.count(rates.tire, dtS); n > 0; n--) {
			const away = 30 + 60 * r();
			this.pool.spawn(
				{
					x: baseX - f.x * 0.3 * len,
					y: baseY - f.y * 0.3 * len,
					vx: -f.x * speed * 0.15 + u.x * away,
					vy: -f.y * speed * 0.15 + u.y * away,
					lifeS: 0.9 + 0.6 * r(),
					sizePx: 0.22 * len,
					seed: r(),
					color: TIRE_COLOR,
				},
				tS,
				z,
			);
		}
		for (let n = this.booster.count(rates.booster, dtS); n > 0; n--) {
			this.nozzle = 1 - this.nozzle;
			const side = (this.nozzle === 0 ? -1 : 1) * NOZZLE_SHARE * len;
			const v = (len / 128) * (260 + 200 * r());
			const spread = (r() - 0.5) * 0.3 * v;
			this.pool.spawn(
				{
					x: baseX + f.x * side,
					y: baseY + f.y * side,
					vx: -u.x * v + f.x * spread,
					vy: -u.y * v + f.y * spread,
					lifeS: 0.35 + 0.25 * r(),
					sizePx: 0.14 * len,
					seed: r(),
					color: BOOSTER_COLOR,
				},
				tS,
				z,
			);
		}
		for (let n = this.dust.count(rates.dust, dtS); n > 0; n--) {
			const dir = r() < 0.5 ? -1 : 1;
			this.pool.spawn(
				{
					x: pose.x + (r() - 0.5) * 0.8 * len,
					y: 3,
					vx: dir * (60 + 160 * r()),
					vy: 20 + 50 * r(),
					lifeS: 0.8 + 0.5 * r(),
					sizePx: 0.16 * len,
					seed: r(),
					color: DUST_COLOR,
				},
				tS,
				z,
			);
		}
	}
}

function runUndo(undo: ReadonlyArray<() => void>): void {
	for (let i = undo.length - 1; i >= 0; i--) {
		try {
			undo[i]?.();
		} catch (err) {
			logOnce("dispose", "The AE86 push run could not free an object.", err);
		}
	}
}

interface RunRig {
	readonly renderer: WebGLRenderer;
	readonly scene: Scene;
	readonly camera: OrthographicCamera;
	readonly car: CarRig;
	readonly particles: RunParticles;
	readonly smokeMaterial: ShaderMaterial;
	readonly viewW: number;
	readonly viewH: number;
}

interface RunClock {
	readonly now: () => number;
	readonly timing: RampTiming;
	readonly expired: () => boolean;
}

const WATCHDOG_MARGIN_S = 2;

function startClock(audio: RunAudio | null, parsed: RampTiming): RunClock {
	const started = audio?.start() ?? null;
	const pageStart = performance.now();
	const pageElapsedS = (): number => (performance.now() - pageStart) / 1000;
	if (audio !== null && started !== null) {
		const source = audio;
		const timing = scaleTiming(parsed, started.durationS);
		return {
			now: () => source.now() - started.startedAt,
			timing,
			expired: () => pageElapsedS() > timing.durationS + WATCHDOG_MARGIN_S,
		};
	}
	return {now: pageElapsedS, timing: parsed, expired: () => false};
}

class RunLoop {
	private raf = 0;
	private done = false;
	private lastT = 0;
	private viewW: number;
	private viewH: number;
	private carSize: {lengthPx: number; heightPx: number};
	private clock: RunClock | null = null;
	private resolve: (ok: boolean) => void = () => undefined;
	private readonly onAbort = (): void => this.end(false);
	private readonly onLost = (): void => this.end(false);
	private readonly onFrame = (): void => this.frame();

	constructor(
		private readonly rig: RunRig,
		private readonly canvas: HTMLCanvasElement,
		private readonly signal: AbortSignal,
		private readonly audio: RunAudio | null,
		private readonly parsed: RampTiming,
	) {
		this.viewW = rig.viewW;
		this.viewH = rig.viewH;
		this.carSize = rig.car.setLength(carLengthPx(this.viewW));
	}

	play(): Promise<boolean> {
		return new Promise<boolean>((resolve) => {
			this.resolve = resolve;
			this.signal.addEventListener("abort", this.onAbort, {once: true});
			this.canvas.addEventListener("webglcontextlost", this.onLost, {once: true});
			this.clock = startClock(this.audio, this.parsed);
			this.raf = requestAnimationFrame(this.onFrame);
		});
	}

	private end(ok: boolean): void {
		if (this.done) return;
		this.done = true;
		cancelAnimationFrame(this.raf);
		this.signal.removeEventListener("abort", this.onAbort);
		this.canvas.removeEventListener("webglcontextlost", this.onLost);
		this.resolve(ok);
	}

	private frame(): void {
		const clock = this.clock;
		if (this.done || clock === null) return;
		try {
			const t = clock.now();
			if (t >= clock.timing.durationS || clock.expired()) {
				this.end(true);
				return;
			}
			this.update(t, clock.timing);
			this.rig.renderer.render(this.rig.scene, this.rig.camera);
			this.raf = requestAnimationFrame(this.onFrame);
		} catch (err) {
			logOnce("frame", "The AE86 push run stopped on a render error.", err);
			this.end(false);
		}
	}

	private fitWindow(): void {
		const w = window.innerWidth;
		const h = window.innerHeight;
		if (!(w > 0 && h > 0) || (w === this.viewW && h === this.viewH)) return;
		this.viewW = w;
		this.viewH = h;
		this.rig.renderer.setSize(w, h, false);
		resizeCamera(this.rig.camera, w, h);
		this.carSize = this.rig.car.setLength(carLengthPx(w));
	}

	private update(t: number, timing: RampTiming): void {
		const {car, particles, smokeMaterial} = this.rig;
		this.fitWindow();
		const dt = Math.min(Math.max(t - this.lastT, 0), MAX_EMIT_STEP_S);
		this.lastT = t;
		const pose = rampPose(t, {w: this.viewW, h: this.viewH}, timing, this.carSize);
		car.apply(pose, t, dt);
		particles.emit(t, dt, pose, rampEmitters(t, timing, pose), car);
		particles.pool.flush();
		smokeMaterial.uniforms["uTime"]!.value = t;
	}
}

async function renderRun(
	opts: Ae86RunOptions,
	timing: RampTiming,
	glbBytes: ArrayBuffer,
	atlas: Texture | null,
	audio: RunAudio | null,
): Promise<boolean> {
	const {host, cssWidth, cssHeight, signal} = opts;
	const undo: Array<() => void> = [];
	if (atlas !== null) undo.push(() => atlas.dispose());
	const canvas = createCanvas(host);
	undo.push(() => canvas.remove());

	try {
		const renderer = createRenderer(
			canvas,
			cssWidth,
			cssHeight,
			undo,
			opts.seams?.createWebGL ?? ((params) => new WebGLRenderer(params)),
		);
		const scene = new Scene();
		undo.push(() => disposeTree(scene));
		const makeEnvironment = opts.seams?.createEnvironment ?? addEnvironment;
		const envMap = makeEnvironment(renderer, scene, undo);
		addLights(scene);
		const camera = createCamera(cssWidth, cssHeight);

		const model = await parseCar(glbBytes);
		if (signal.aborted) return false;
		const flameGeometry = createFlameGeometry();
		const flameMaterial = createFlameMaterial();
		undo.push(() => {
			flameGeometry.dispose();
			flameMaterial.dispose();
		});
		const car = new CarRig(model, envMap, flameGeometry, flameMaterial);
		scene.add(car.root);

		const smokeMaterial = createSmokeMaterial(atlas);
		const pool = new SmokePool(smokeMaterial);
		scene.add(pool.mesh);

		const rig: RunRig = {
			renderer,
			scene,
			camera,
			car,
			particles: new RunParticles(pool),
			smokeMaterial,
			viewW: cssWidth,
			viewH: cssHeight,
		};
		return await new RunLoop(rig, canvas, signal, audio, timing).play();
	} finally {
		runUndo(undo);
	}
}
