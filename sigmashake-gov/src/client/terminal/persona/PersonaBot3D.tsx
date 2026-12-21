import {Canvas, useFrame, useThree} from "@react-three/fiber";
import {RoundedBox} from "@react-three/drei";
import {useEffect, useMemo, useRef, useState} from "react";
import {CanvasTexture, SRGBColorSpace, type Group} from "three";
import {subscribeTheme} from "../../hooks/useTheme";
import {releaseWebglContext} from "../backgrounds/releaseContexts";
import {releaseWebglSlot, retainWebglSlot} from "../Terminal";
import {
  DEFAULT_FACE_PALETTE,
  resolveFacePalette,
  samePalette,
  drawFace,
  faceFrame,
  type FacePalette,
  type PersonaMood,
} from "./botFace";
import PersonaFace2D, {usePrefersReducedMotion} from "./PersonaFace2D";
import {acquirePersonaSlot, type PersonaSlot} from "./webglPersonaSlot";

export interface PersonaBot3DProps {
  mood: PersonaMood;
  level?: number;
  className?: string;
  onFallback?: () => void;
}

const MAX_FPS = 10;
const FRAME_MS = 1000 / MAX_FPS;
const MAX_DPR = 1.5;
const FACE_W = 256;
const FACE_H = 160;

const BODY = "#aab4c2";
const BODY_DARK = "#5b6675";
const BEZEL = "#0b0f14";

type Mode = "pending" | "3d" | "2d";

function readPalette(): FacePalette {
  const style = getComputedStyle(document.documentElement);
  return resolveFacePalette((name) => style.getPropertyValue(name));
}

function webglSupported(): boolean {
  try {
    const canvas = document.createElement("canvas");
    const gl = canvas.getContext("webgl2") ?? canvas.getContext("webgl");
    if (gl === null) return false;
    releaseWebglContext(canvas);
    return true;
  } catch {
    return false;
  }
}

function makeFaceCanvas(): HTMLCanvasElement {
  const canvas = document.createElement("canvas");
  canvas.width = FACE_W;
  canvas.height = FACE_H;
  return canvas;
}

interface SceneProps {
  mood: PersonaMood;
  level: number;
  reduced: boolean;
  active: boolean;
  palette: FacePalette;
}

function Pacer({reduced, active}: Pick<SceneProps, "reduced" | "active">) {
  const invalidate = useThree((s) => s.invalidate);
  useEffect(() => {
    if (!active) return;
    invalidate();
    if (reduced) return;
    const id = window.setInterval(() => invalidate(), FRAME_MS);
    return () => window.clearInterval(id);
  }, [active, reduced, invalidate]);
  return null;
}

function Bot({mood, level, reduced, palette}: Omit<SceneProps, "active">) {
  const headRef = useRef<Group>(null);
  const live = useRef({mood, level, reduced, palette});
  live.current = {mood, level, reduced, palette};
  const pointer = useRef({x: 0, y: 0});

  const face = useMemo(() => {
    const canvas = makeFaceCanvas();
    const texture = new CanvasTexture(canvas);
    texture.colorSpace = SRGBColorSpace;
    return {canvas, texture};
  }, []);
  const chest = useMemo(() => {
    const canvas = makeFaceCanvas();
    const texture = new CanvasTexture(canvas);
    texture.colorSpace = SRGBColorSpace;
    return {canvas, texture};
  }, []);

  useEffect(() => {
    const ctx = chest.canvas.getContext("2d");
    if (ctx === null) return;
    ctx.fillStyle = DEFAULT_FACE_PALETTE.screen;
    ctx.fillRect(0, 0, FACE_W, FACE_H);
    ctx.fillStyle = palette.ink;
    ctx.font = `bold ${Math.round(FACE_H * 0.8)}px serif`;
    ctx.textAlign = "center";
    ctx.textBaseline = "middle";
    ctx.fillText("Σ", FACE_W / 2, FACE_H / 2);
    chest.texture.needsUpdate = true;
  }, [chest, palette]);

  useEffect(
    () => () => {
      face.texture.dispose();
      chest.texture.dispose();
    },
    [face, chest],
  );

  useEffect(() => {
    const onMove = (event: PointerEvent): void => {
      pointer.current = {
        x: (event.clientX / Math.max(1, window.innerWidth)) * 2 - 1,
        y: (event.clientY / Math.max(1, window.innerHeight)) * 2 - 1,
      };
    };
    window.addEventListener("pointermove", onMove, {passive: true});
    return () => window.removeEventListener("pointermove", onMove);
  }, []);

  useFrame(() => {
    const cur = live.current;
    const tMs = cur.reduced ? 0 : performance.now();
    const ctx = face.canvas.getContext("2d");
    if (ctx !== null) {
      drawFace(ctx, faceFrame(cur.mood, tMs, cur.level), FACE_W, FACE_H, cur.palette);
      face.texture.needsUpdate = true;
    }
    const head = headRef.current;
    if (head === null) return;
    if (cur.reduced) {
      head.position.y = 0;
      head.rotation.set(0, 0, 0);
      return;
    }
    head.position.y = Math.sin(tMs / 625) * 0.04;
    const targetY = pointer.current.x * 0.35;
    const targetX = pointer.current.y * 0.15;
    head.rotation.y += (targetY - head.rotation.y) * 0.3;
    head.rotation.x += (targetX - head.rotation.x) * 0.3;
  });

  const tip = mood === "alert" ? palette.amber : palette.ink;
  return (
    <group position={[0, -0.2, 0]}>
      <group ref={headRef}>
        <RoundedBox args={[1.3, 1.0, 1.0]} radius={0.22} smoothness={3} position={[0, 0.95, 0]}>
          <meshStandardMaterial color={BODY} roughness={0.5} metalness={0.2} />
        </RoundedBox>
        <RoundedBox args={[1.1, 0.78, 0.04]} radius={0.06} smoothness={2} position={[0, 0.95, 0.5]}>
          <meshStandardMaterial color={BEZEL} roughness={0.2} metalness={0.4} />
        </RoundedBox>
        <mesh position={[0, 0.95, 0.525]}>
          <planeGeometry args={[1.0, 0.625]} />
          <meshBasicMaterial map={face.texture} toneMapped={false} />
        </mesh>
        <mesh position={[0, 1.6, 0]}>
          <cylinderGeometry args={[0.03, 0.03, 0.35, 8]} />
          <meshStandardMaterial color={BODY_DARK} />
        </mesh>
        <mesh position={[0, 1.8, 0]}>
          <sphereGeometry args={[0.08, 12, 12]} />
          <meshStandardMaterial color={tip} emissive={tip} emissiveIntensity={1.4} toneMapped={false} />
        </mesh>
      </group>
      <mesh position={[0, 0.37, 0]}>
        <cylinderGeometry args={[0.12, 0.12, 0.2, 10]} />
        <meshStandardMaterial color={BODY_DARK} />
      </mesh>
      <RoundedBox args={[0.9, 0.7, 0.7]} radius={0.16} smoothness={3} position={[0, -0.05, 0]}>
        <meshStandardMaterial color={BODY} roughness={0.5} metalness={0.2} />
      </RoundedBox>
      <mesh position={[0, -0.05, 0.356]}>
        <planeGeometry args={[0.44, 0.275]} />
        <meshBasicMaterial map={chest.texture} toneMapped={false} />
      </mesh>
      <RoundedBox args={[0.22, 0.4, 0.22]} radius={0.08} smoothness={2} position={[-0.6, -0.05, 0]}>
        <meshStandardMaterial color={BODY_DARK} roughness={0.6} />
      </RoundedBox>
      <RoundedBox args={[0.22, 0.4, 0.22]} radius={0.08} smoothness={2} position={[0.6, -0.05, 0]}>
        <meshStandardMaterial color={BODY_DARK} roughness={0.6} />
      </RoundedBox>
    </group>
  );
}

function Scene(props: SceneProps) {
  return (
    <>
      <ambientLight intensity={0.9} />
      <directionalLight position={[2, 3, 4]} intensity={1.6} />
      <Pacer key={props.mood} reduced={props.reduced} active={props.active} />
      <Bot mood={props.mood} level={props.level} reduced={props.reduced} palette={props.palette} />
    </>
  );
}

export default function PersonaBot3D({mood, level = 0, className, onFallback}: PersonaBot3DProps) {
  const [mode, setMode] = useState<Mode>("pending");
  const [visible, setVisible] = useState(true);
  const [pageHidden, setPageHidden] = useState(() => document.hidden);
  const [palette, setPalette] = useState<FacePalette>(DEFAULT_FACE_PALETTE);
  const reduced = usePrefersReducedMotion();
  const wrapRef = useRef<HTMLDivElement>(null);
  const glRef = useRef<HTMLCanvasElement | null>(null);
  const slotRef = useRef<PersonaSlot | null>(null);
  const onFallbackRef = useRef(onFallback);
  onFallbackRef.current = onFallback;

  useEffect(() => {
    const loseGl = (): void => {
      if (glRef.current !== null) releaseWebglContext(glRef.current);
      glRef.current = null;
    };
    const slot = acquirePersonaSlot({retain: retainWebglSlot, release: releaseWebglSlot}, () => {
      loseGl();
      setMode("2d");
    });
    if (slot === null || !webglSupported()) {
      slot?.release();
      setMode("2d");
      onFallbackRef.current?.();
      return;
    }
    slotRef.current = slot;
    const refreshPalette = (): void => {
      const next = readPalette();
      setPalette((prev) => (samePalette(prev, next) ? prev : next));
    };
    refreshPalette();
    const stopTheme = subscribeTheme(refreshPalette);
    setMode("3d");
    return () => {
      stopTheme();
      slot.release();
      slotRef.current = null;
      loseGl();
    };
  }, []);

  useEffect(() => {
    const onChange = (): void => setPageHidden(document.hidden);
    document.addEventListener("visibilitychange", onChange);
    return () => document.removeEventListener("visibilitychange", onChange);
  }, []);

  useEffect(() => {
    const el = wrapRef.current;
    if (el === null || typeof IntersectionObserver === "undefined") return;
    const observer = new IntersectionObserver((entries) => {
      const last = entries[entries.length - 1];
      if (last !== undefined) setVisible(last.isIntersecting);
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  return (
    <div
      ref={wrapRef}
      className={className}
      style={{position: "relative", width: "100%", height: "100%", minHeight: 120}}
    >
      {mode === "3d" ? (
        <div aria-hidden="true" style={{width: "100%", height: "100%"}}>
          <Canvas
            frameloop="demand"
            dpr={[1, MAX_DPR]}
            shadows={false}
            camera={{position: [0, 0.4, 4.4], fov: 35}}
            gl={{antialias: true, alpha: true, powerPreference: "low-power"}}
            onCreated={({gl}) => {
              glRef.current = gl.domElement;
              gl.domElement.addEventListener("webglcontextlost", (event) => {
                event.preventDefault();
                slotRef.current?.release();
                setMode("2d");
              });
            }}
          >
            <Scene
              mood={mood}
              level={level}
              reduced={reduced}
              active={visible && !pageHidden}
              palette={palette}
            />
          </Canvas>
        </div>
      ) : (
        <PersonaFace2D mood={mood} level={level} />
      )}
    </div>
  );
}
