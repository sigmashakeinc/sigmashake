'use client';

import { useEffect, useRef } from 'react';
import { Mesh, Program, Renderer, Triangle } from 'ogl';
import './GhostFibers.css';

const hexToRgb = hex => {
  const value = hex.trim().replace(/^#/, '');
  const normalized = value.length === 3 ? value.replace(/./g, channel => channel + channel) : value;
  const match = /^([a-f\d]{2})([a-f\d]{2})([a-f\d]{2})$/i.exec(normalized);
  if (!match) return [1, 1, 1];
  return [parseInt(match[1], 16) / 255, parseInt(match[2], 16) / 255, parseInt(match[3], 16) / 255];
};

const setColor = (uniform, hex) => {
  const color = hexToRgb(hex);
  uniform.value[0] = color[0];
  uniform.value[1] = color[1];
  uniform.value[2] = color[2];
};

const vertex = `#version 300 es
in vec2 position;

void main() {
  gl_Position = vec4(position, 0.0, 1.0);
}
`;

const fragment = `#version 300 es
precision highp float;

uniform vec2 uResolution;
uniform float uTime;
uniform float uSpeed;
uniform float uScale;
uniform float uRotation;
uniform float uLayers;
uniform float uWaveAmplitude;
uniform float uWaveFrequency;
uniform float uWaveSpeed;
uniform float uLayerSpeed;
uniform float uTwist;
uniform float uTwistFrequency;
uniform float uTwistSpeed;
uniform float uLineFrequency;
uniform float uLineSpacing;
uniform float uLineSharpness;
uniform float uGlowFalloff;
uniform float uGlowIntensity;
uniform float uBrightness;
uniform float uBlueBoost;
uniform float uVignette;
uniform float uGrain;
uniform float uRotationSpeed;
uniform float uLightMode;
uniform float uTransparent;
uniform vec3 uLineColor;
uniform vec3 uGlowColor;

out vec4 fragColor;

#define MAX_LAYERS 10

mat2 rotate2d(float angle) {
  float sine = sin(angle);
  float cosine = cos(angle);
  return mat2(cosine, -sine, sine, cosine);
}

float grainHash(vec2 point) {
  point = floor(point);
  float hash = 52.9829189 * fract(dot(point, vec2(0.065, 0.005)));
  return fract(hash);
}

float layeredGrain(vec2 fragmentPixel) {
  vec2 point = mod(fragmentPixel + vec2(uTime * 30.0, -uTime * 21.0), 1024.0);
  vec2 rotated = mat2(0.8, -0.5, 0.5, 0.8) * point;
  float grain = 0.0;
  grain += 0.40 * grainHash(rotated);
  grain += 0.25 * grainHash(rotated * 2.0 + 17.0);
  grain += 0.20 * grainHash(rotated * 4.0 + 47.0);
  grain += 0.10 * grainHash(rotated * 8.0 + 113.0);
  grain += 0.05 * grainHash(rotated * 16.0 + 191.0);
  return grain;
}

void main() {
  vec2 resolution = max(uResolution, vec2(1.0));
  vec2 uv = (2.0 * gl_FragCoord.xy - resolution) / resolution.y;
  float time = uTime * uSpeed;
  vec3 backdrop = mix(vec3(0.070588, 0.058824, 0.090196), vec3(1.0), step(0.5, uLightMode));
  vec3 centerTone = max(uLineColor * 0.85567 - uGlowColor * 0.06186, vec3(0.0));
  vec3 cloudTone = uLineColor * 0.19588 + uGlowColor * 0.2268;
  vec2 p = uv;
  p /= max(uScale, 0.05);
  p = rotate2d(radians(uRotation) + time * uRotationSpeed) * p;
  vec3 color = vec3(0.0);
  float fiberField = 0.0;

  for (int index = 0; index < MAX_LAYERS; index++) {
    float fi = float(index) + 1.0;
    if (fi > uLayers) break;

    p += uWaveAmplitude * sin(p.yx * fi * uWaveFrequency + time * (uWaveSpeed + fi * uLayerSpeed));

    float radius = length(p);
    float polarAngle = atan(p.y, p.x);
    polarAngle += sin(radius * uTwistFrequency - time * uTwistSpeed + fi) * uTwist;
    p = vec2(cos(polarAngle), sin(polarAngle)) * radius;

    float lines = abs(sin(p.x * (uLineFrequency + fi * uLineSpacing) + sin(p.y * 3.0 + time)));
    lines = pow(max(0.0, 1.0 - lines), uLineSharpness);
    fiberField += lines / fi;
    color += uLineColor * lines / fi;

    float glow = exp(-uGlowFalloff * abs(sin(p.x * 3.0 + time + fi)));
    color += uGlowColor * glow * uGlowIntensity / (fi * 2.0);
  }

  float center = exp(-2.2 * dot(uv, uv));
  color += centerTone * center;

  float cloud = exp(-1.5 * length(uv + vec2(sin(time * 0.3) * 0.25, cos(time * 0.25) * 0.18)));
  color += cloudTone * cloud;

  float vignette = 1.0 - smoothstep(0.35, 1.45, length(uv));
  color *= mix(1.0 - uVignette, 1.0, vignette);
  color = 1.0 - exp(-color * uBrightness);
  color.b *= uBlueBoost;

  vec3 outputColor;
  if (uLightMode > 0.5) {
    float edgeFade = mix(1.0 - uVignette, 1.0, vignette);
    float fibers = pow(smoothstep(0.12, 1.05, fiberField) * edgeFade, 1.5);
    float atmosphere = (center * 0.025 + cloud * 0.015) * edgeFade;
    vec3 fiberInk = mix(backdrop, uLineColor, 0.52);
    vec3 airColor = mix(backdrop, uGlowColor, 0.16);

    outputColor = mix(backdrop, airColor, atmosphere);
    outputColor = mix(outputColor, fiberInk, fibers * 0.3);
  } else {
    outputColor = backdrop + color;
  }

  float noise = (layeredGrain(gl_FragCoord.xy) - 0.5) * uGrain;
  outputColor = clamp(outputColor + noise, 0.0, 1.0);
  fragColor = vec4(outputColor, 1.0);

  if (uTransparent > 0.5) {
    float edgeFade = mix(1.0 - uVignette, 1.0, vignette);
    vec3 premultiplied;
    float inkAlpha;
    if (uLightMode > 0.5) {
      inkAlpha = clamp(pow(smoothstep(0.12, 1.05, fiberField) * edgeFade, 1.5) * 0.3, 0.0, 1.0);
      premultiplied = mix(vec3(1.0), uLineColor, 0.52) * inkAlpha;
    } else {
      vec3 ink = clamp(color, 0.0, 1.0);
      float peak = max(ink.r, max(ink.g, ink.b));
      inkAlpha = clamp(peak * 2.5, 0.0, 1.0);
      premultiplied = ink / max(peak, 1e-3) * inkAlpha;
    }
    fragColor = vec4(premultiplied, inkAlpha);
  }
}
`;

export const STILL_START_DELAY_MS = 2000;
export const STILL_IDLE_TIMEOUT_MS = 2000;
export const STILL_TYPING_WINDOW_MS = 1000;
export const STILL_RESIZE_DEBOUNCE_MS = 400;
export const STILL_RESIZE_RATIO = 0.02;

export const createUniforms = transparent => ({
  uResolution: { value: new Float32Array([1, 1]) },
  uTime: { value: 0 },
  uSpeed: { value: 0.2 },
  uScale: { value: 2 },
  uRotation: { value: 0 },
  uRotationSpeed: { value: 0.25 },
  uLayers: { value: 4 },
  uWaveAmplitude: { value: 0.015 },
  uWaveFrequency: { value: 3 },
  uWaveSpeed: { value: 0.15 },
  uLayerSpeed: { value: 0.08 },
  uTwist: { value: 0.1 },
  uTwistFrequency: { value: 5 },
  uTwistSpeed: { value: 1.2 },
  uLineFrequency: { value: 5 },
  uLineSpacing: { value: 2 },
  uLineSharpness: { value: 16 },
  uGlowFalloff: { value: 10 },
  uGlowIntensity: { value: 1.6 },
  uBrightness: { value: 2 },
  uBlueBoost: { value: 1.25 },
  uVignette: { value: 0.8 },
  uGrain: { value: 0.05 },
  uLightMode: { value: 0 },
  uTransparent: { value: transparent ? 1 : 0 },
  uLineColor: { value: new Float32Array(hexToRgb('#140E35')) },
  uGlowColor: { value: new Float32Array(hexToRgb('#3437A0')) }
});

export const applyUniformProps = (uniforms, props) => {
  setColor(uniforms.uLineColor, props.lineColor);
  setColor(uniforms.uGlowColor, props.glowColor);
  uniforms.uSpeed.value = props.speed;
  uniforms.uScale.value = props.scale;
  uniforms.uRotation.value = props.rotation;
  uniforms.uRotationSpeed.value = props.rotationSpeed;
  uniforms.uLayers.value = Math.min(Math.max(Math.round(props.layers), 1), 10);
  uniforms.uWaveAmplitude.value = props.waveAmplitude;
  uniforms.uWaveFrequency.value = props.waveFrequency;
  uniforms.uWaveSpeed.value = props.waveSpeed;
  uniforms.uLayerSpeed.value = props.layerSpeed;
  uniforms.uTwist.value = props.twist;
  uniforms.uTwistFrequency.value = props.twistFrequency;
  uniforms.uTwistSpeed.value = props.twistSpeed;
  uniforms.uLineFrequency.value = props.lineFrequency;
  uniforms.uLineSpacing.value = props.lineSpacing;
  uniforms.uLineSharpness.value = props.lineSharpness;
  uniforms.uGlowFalloff.value = props.glowFalloff;
  uniforms.uGlowIntensity.value = props.glowIntensity;
  uniforms.uBrightness.value = props.brightness;
  uniforms.uBlueBoost.value = props.blueBoost;
  uniforms.uVignette.value = props.vignette;
  uniforms.uGrain.value = props.grain;
  uniforms.uLightMode.value = props.lightMode ? 1 : 0;
};

const releaseGl = gl => {
  try {
    gl?.getExtension('WEBGL_lose_context')?.loseContext();
  } catch {
    return;
  }
};

export const snapshotStill = ({ container, width, height, dpr, props, ogl, transparent = true }) => {
  const doc = container.ownerDocument;
  let gl = null;
  try {
    const renderer = new ogl.Renderer({
      canvas: doc.createElement('canvas'),
      webgl: 2,
      alpha: transparent,
      premultipliedAlpha: transparent,
      antialias: false,
      dpr: Math.min(Math.max(dpr, 0.5), 2)
    });
    gl = renderer.gl;
    if (!renderer.isWebgl2) return null;
    if (transparent) gl.clearColor(0, 0, 0, 0);
    renderer.setSize(width, height);
    const geometry = new ogl.Triangle(gl);
    const program = new ogl.Program(gl, { vertex, fragment, uniforms: createUniforms(transparent) });
    if (!program.program || !gl.getProgramParameter(program.program, gl.LINK_STATUS)) return null;
    applyUniformProps(program.uniforms, props);
    program.uniforms.uResolution.value[0] = gl.drawingBufferWidth;
    program.uniforms.uResolution.value[1] = gl.drawingBufferHeight;
    renderer.render({ scene: new ogl.Mesh(gl, { geometry, program }) });
    const out = doc.createElement('canvas');
    out.width = gl.drawingBufferWidth;
    out.height = gl.drawingBufferHeight;
    const context = out.getContext('2d');
    if (!context) return null;
    context.drawImage(gl.canvas, 0, 0);
    out.style.width = '100%';
    out.style.height = '100%';
    out.style.display = 'block';
    out.setAttribute('aria-hidden', 'true');
    return out;
  } catch {
    return null;
  } finally {
    releaseGl(gl);
  }
};

const after = (ms, fn) => {
  if (typeof AbortSignal.timeout !== 'function') {
    const id = setInterval(() => {
      clearInterval(id);
      fn();
    }, ms);
    return () => clearInterval(id);
  }
  const controller = new AbortController();
  AbortSignal.timeout(ms).addEventListener('abort', () => fn(), {
    once: true,
    signal: controller.signal
  });
  return () => controller.abort();
};

export const createStillEnv = container => {
  const win = container.ownerDocument.defaultView ?? window;
  return {
    now: () => win.performance.now(),
    schedule: (fn, ms) => after(ms, fn),
    cancel: handle => handle(),
    requestIdle:
      typeof win.requestIdleCallback === 'function'
        ? (fn, timeoutMs) => win.requestIdleCallback(fn, { timeout: timeoutMs })
        : null,
    cancelIdle: handle => win.cancelIdleCallback?.(handle),
    addKeydown: fn => {
      win.addEventListener('keydown', fn, true);
      return () => win.removeEventListener('keydown', fn, true);
    },
    observeResize: (target, fn) => {
      const observer = new ResizeObserver(fn);
      observer.observe(target);
      return () => observer.disconnect();
    }
  };
};

const sizeChanged = (from, to) =>
  Math.abs(to.width - from.width) > from.width * STILL_RESIZE_RATIO ||
  Math.abs(to.height - from.height) > from.height * STILL_RESIZE_RATIO;

const createStartGate = ({ env, run }) => {
  let disposed = false;
  let scheduled = false;
  let timerHandle = null;
  let idleHandle = null;
  let lastKeydown = -Infinity;

  const typingWait = () => STILL_TYPING_WINDOW_MS - (env.now() - lastKeydown);

  const queue = delay => {
    if (disposed || scheduled) return;
    scheduled = true;
    timerHandle = env.schedule(onTimer, delay);
  };

  const retryAfterTyping = wait => {
    scheduled = false;
    queue(wait);
  };

  const fire = () => {
    scheduled = false;
    run();
  };

  const onTimer = () => {
    timerHandle = null;
    const wait = typingWait();
    if (wait > 0) {
      retryAfterTyping(wait);
      return;
    }
    if (env.requestIdle) idleHandle = env.requestIdle(onIdle, STILL_IDLE_TIMEOUT_MS);
    else fire();
  };

  const onIdle = () => {
    idleHandle = null;
    const wait = typingWait();
    if (wait > 0) {
      retryAfterTyping(wait);
      return;
    }
    fire();
  };

  const removeKeydown = env.addKeydown(() => {
    lastKeydown = env.now();
  });

  return {
    queue,
    dispose() {
      disposed = true;
      if (timerHandle !== null) env.cancel(timerHandle);
      if (idleHandle !== null) env.cancelIdle(idleHandle);
      timerHandle = null;
      idleHandle = null;
      removeKeydown();
    }
  };
};

export const createStillController = ({
  container,
  dpr,
  getProps,
  onUnavailable,
  env = createStillEnv(container),
  ogl = { Renderer, Triangle, Program, Mesh },
  transparent = true,
  startDelay = STILL_START_DELAY_MS
}) => {
  let disposed = false;
  let failed = false;
  let resizeHandle = null;
  let drawnSize = null;
  let current = null;

  const measure = () => {
    const rect = container.getBoundingClientRect();
    return { width: Math.floor(rect.width), height: Math.floor(rect.height) };
  };

  const draw = () => {
    if (disposed) return;
    const size = measure();
    if (size.width < 1 || size.height < 1) return;
    const out = snapshotStill({
      container,
      width: size.width,
      height: size.height,
      dpr,
      props: getProps(),
      ogl,
      transparent
    });
    if (out === null) {
      if (current === null) {
        failed = true;
        onUnavailable();
      }
      return;
    }
    container.appendChild(out);
    if (current !== null && current.parentNode === container) container.removeChild(current);
    current = out;
    drawnSize = size;
  };

  const gate = createStartGate({ env, run: draw });
  const queue = delay => {
    if (failed) return;
    gate.queue(delay);
  };

  const settleResize = () => {
    resizeHandle = null;
    if (disposed || failed) return;
    const size = measure();
    if (size.width < 1 || size.height < 1) return;
    if (drawnSize !== null && !sizeChanged(drawnSize, size)) return;
    queue(0);
  };

  const onResize = () => {
    if (disposed || failed) return;
    if (resizeHandle !== null) env.cancel(resizeHandle);
    resizeHandle = env.schedule(settleResize, STILL_RESIZE_DEBOUNCE_MS);
  };

  const stopResize = env.observeResize(container, onResize);
  queue(startDelay);

  return {
    invalidate() {
      queue(STILL_START_DELAY_MS);
    },
    dispose() {
      disposed = true;
      if (resizeHandle !== null) env.cancel(resizeHandle);
      resizeHandle = null;
      gate.dispose();
      stopResize();
      if (current !== null && current.parentNode === container) container.removeChild(current);
      current = null;
    }
  };
};

const SOFTWARE_RENDERER = /llvmpipe|softpipe|swiftshader|software|lavapipe/i;
// WebKit (WebKitGTK and WPE included) answers the debug-info extension with a fixed
// placeholder on every platform, so the name proves nothing about the real renderer.
const MASKED_RENDERER = /^\s*(apple gpu|webkit webgl)\b/i;
let rendererVerdict = null;
let rendererVerified = false;

export const isSoftwareRendererName = name => typeof name === 'string' && SOFTWARE_RENDERER.test(name);
export const isMaskedRendererName = name => typeof name === 'string' && MASKED_RENDERER.test(name);

// Reads the unmasked renderer name once per page. A missing extension is hardware:
// the name is not guessed from gl.RENDERER in that case. `verified` is false when the
// verdict rests on no name or on a masked one: the measured frame cost decides then.
const inspectRenderer = gl => {
  try {
    const ext = gl.getExtension('WEBGL_debug_renderer_info');
    if (!ext) return { verdict: 'hardware', verified: false };
    const unmasked = gl.getParameter(ext.UNMASKED_RENDERER_WEBGL);
    const name = typeof unmasked === 'string' && unmasked.length > 0 ? unmasked : gl.getParameter(gl.RENDERER);
    if (isSoftwareRendererName(name)) return { verdict: 'software', verified: true };
    const named = typeof name === 'string' && name.length > 0;
    return { verdict: 'hardware', verified: named && !isMaskedRendererName(name) };
  } catch {
    return { verdict: 'hardware', verified: false };
  }
};

export const probeRendererVerdict = gl => inspectRenderer(gl).verdict;

export const getRendererVerdict = () => rendererVerdict;
export const resetRendererVerdict = () => {
  rendererVerdict = null;
  rendererVerified = false;
};

// One frame, drawn and read back, costs a few milliseconds on a GPU and tens of
// milliseconds when the rasterizer runs on the CPU. The first frames carry the shader
// warm-up and are skipped; the median of the next ones is compared with the limit.
export const FRAME_COST_WARMUP_FRAMES = 2;
export const FRAME_COST_SAMPLES = 3;
export const SOFTWARE_FRAME_COST_MS = 24;

const READBACK_PIXEL = new Uint8Array(4);

const readBackPixel = gl => {
  try {
    if (typeof gl.readPixels !== 'function') return false;
    gl.readPixels(0, 0, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, READBACK_PIXEL);
    return true;
  } catch {
    return false;
  }
};

export const medianCost = costs => {
  const sorted = [...costs].sort((a, b) => a - b);
  return sorted[Math.floor(sorted.length / 2)] ?? 0;
};

export const LOW_POWER_FPS = 30;
export const LOW_POWER_DPR_SCALE = 0.75;

export const lowPowerDpr = ratio =>
  Math.min(1, LOW_POWER_DPR_SCALE * (Number.isFinite(ratio) && ratio > 0 ? ratio : 1));

export const frameDue = (now, lastRender, fps) => now - lastRender >= 1000 / fps - 0.5;

export const nextRenderBase = (now, lastRender, fps) => {
  const interval = 1000 / fps;
  return now - lastRender > 2 * interval ? now : lastRender + interval;
};

export const createAnimatedEnv = container => {
  const doc = container.ownerDocument;
  const win = doc.defaultView ?? window;
  const reduced = win.matchMedia('(prefers-reduced-motion: reduce)');
  return {
    ...createStillEnv(container),
    raf: fn => win.requestAnimationFrame(fn),
    cancelRaf: handle => win.cancelAnimationFrame(handle),
    isHidden: () => doc.hidden,
    addVisibility: fn => {
      doc.addEventListener('visibilitychange', fn);
      return () => doc.removeEventListener('visibilitychange', fn);
    },
    observeVisible: (target, fn) => {
      const observer = new IntersectionObserver(
        ([entry]) => {
          if (entry) fn(entry.isIntersecting);
        },
        { threshold: 0 }
      );
      observer.observe(target);
      return () => observer.disconnect();
    },
    reducedMotion: () => reduced.matches,
    addReducedMotion: fn => {
      reduced.addEventListener('change', fn);
      return () => reduced.removeEventListener('change', fn);
    },
    devicePixelRatio: () => win.devicePixelRatio
  };
};

export const createAnimatedController = ({
  container,
  dpr,
  transparent = true,
  getFps,
  getProps,
  paused = false,
  onUnavailable,
  env = createAnimatedEnv(container),
  ogl = { Renderer, Triangle, Program, Mesh }
}) => {
  let disposed = false;
  let failed = false;
  let isPaused = paused;
  let isVisible = true;
  let live = null;
  let frameId = null;
  let elapsed = 0;
  let previousTime = 0;
  let lastRender = 0;
  let stopResize = null;
  let stopVisible = null;
  let stopVisibility = null;
  let stopReduced = null;
  let delegate = null;
  let delegateKey = null;
  let costProbe = null;

  const currentFps = () => Math.min(Math.max(getFps(), 1), LOW_POWER_FPS);
  const canAnimate = () =>
    live !== null && isVisible && !isPaused && !env.isHidden() && !env.reducedMotion();
  const render = () => live.renderer.render({ scene: live.mesh });
  const stopLoop = () => {
    if (frameId !== null) env.cancelRaf(frameId);
    frameId = null;
  };

  // Draws one frame and times it with a read-back. Returns false after it switched to
  // the still snapshot, so the caller must not schedule another frame.
  const probeFrameCost = () => {
    const start = env.now();
    render();
    if (!readBackPixel(live.gl)) {
      costProbe = null;
      return true;
    }
    const cost = env.now() - start;
    costProbe.frames += 1;
    if (costProbe.frames > FRAME_COST_WARMUP_FRAMES) costProbe.costs.push(cost);
    if (costProbe.costs.length < FRAME_COST_SAMPLES) return true;
    const slow = medianCost(costProbe.costs) > SOFTWARE_FRAME_COST_MS;
    costProbe = null;
    if (!slow) {
      rendererVerified = true;
      return true;
    }
    rendererVerdict = 'software';
    teardown();
    switchToStill();
    return false;
  };

  const loop = now => {
    frameId = null;
    if (!canAnimate()) return;
    elapsed += Math.min(Math.max((now - previousTime) / 1000, 0), 0.1);
    previousTime = now;
    if (frameDue(now, lastRender, currentFps())) {
      live.program.uniforms.uTime.value = elapsed;
      if (costProbe !== null) {
        if (!probeFrameCost()) return;
      } else {
        render();
      }
      lastRender = nextRenderBase(now, lastRender, currentFps());
    }
    frameId = env.raf(loop);
  };

  const startLoop = () => {
    if (!canAnimate() || frameId !== null) return;
    previousTime = env.now();
    frameId = env.raf(loop);
  };

  const sync = () => {
    if (canAnimate()) startLoop();
    else stopLoop();
  };

  const resize = () => {
    if (disposed || live === null) return;
    const rect = container.getBoundingClientRect();
    live.renderer.setSize(Math.max(1, Math.floor(rect.width)), Math.max(1, Math.floor(rect.height)));
    live.program.uniforms.uResolution.value[0] = live.gl.drawingBufferWidth;
    live.program.uniforms.uResolution.value[1] = live.gl.drawingBufferHeight;
    render();
  };

  const teardown = () => {
    costProbe = null;
    stopLoop();
    if (stopResize !== null) stopResize();
    if (stopVisible !== null) stopVisible();
    if (stopVisibility !== null) stopVisibility();
    if (stopReduced !== null) stopReduced();
    stopReduced = null;
    stopResize = null;
    stopVisible = null;
    stopVisibility = null;
    if (live === null) return;
    const { gl, canvas } = live;
    live = null;
    if (canvas.parentNode === container) container.removeChild(canvas);
    releaseGl(gl);
  };

  const fail = (gl, reason) => {
    teardown();
    releaseGl(gl);
    if (failed || disposed) return;
    failed = true;
    gate.dispose();
    onUnavailable(reason);
  };

  const onContextLost = event => {
    event?.preventDefault?.();
    fail(null, 'lost');
  };

  const switchToStill = () => {
    gate.dispose();
    delegateKey = JSON.stringify(getProps());
    delegate = createStillController({
      container,
      dpr,
      transparent,
      getProps,
      env,
      ogl,
      startDelay: 0,
      onUnavailable: () => onUnavailable('create')
    });
  };

  const create = () => {
    if (disposed || failed || live !== null || delegate !== null) return;
    if (rendererVerdict === 'software') {
      switchToStill();
      return;
    }
    let gl = null;
    try {
      const renderer = new ogl.Renderer({
        webgl: 2,
        alpha: transparent,
        premultipliedAlpha: transparent,
        antialias: false,
        dpr: Math.min(Math.max(Math.min(dpr, lowPowerDpr(env.devicePixelRatio())), 0.5), 2)
      });
      gl = renderer.gl;
      if (!renderer.isWebgl2) {
        fail(gl, 'create');
        return;
      }
      if (rendererVerdict === null) {
        const inspected = inspectRenderer(gl);
        rendererVerdict = inspected.verdict;
        rendererVerified = inspected.verified;
      }
      if (rendererVerdict === 'software') {
        releaseGl(gl);
        switchToStill();
        return;
      }
      if (transparent) gl.clearColor(0, 0, 0, 0);
      const geometry = new ogl.Triangle(gl);
      const program = new ogl.Program(gl, { vertex, fragment, uniforms: createUniforms(transparent) });
      if (!program.program || !gl.getProgramParameter(program.program, gl.LINK_STATUS)) {
        fail(gl, 'create');
        return;
      }
      applyUniformProps(program.uniforms, getProps());
      const mesh = new ogl.Mesh(gl, { geometry, program });
      const canvas = gl.canvas;
      canvas.style.width = '100%';
      canvas.style.height = '100%';
      canvas.style.display = 'block';
      canvas.setAttribute('aria-hidden', 'true');
      canvas.addEventListener?.('webglcontextlost', onContextLost);
      container.appendChild(canvas);
      live = { renderer, gl, canvas, program, mesh };
      costProbe = rendererVerified ? null : { frames: 0, costs: [] };
    } catch {
      fail(gl, 'create');
      return;
    }
    resize();
    previousTime = env.now();
    lastRender = previousTime;
    stopResize = env.observeResize(container, resize);
    stopVisible = env.observeVisible(container, visible => {
      isVisible = visible;
      sync();
    });
    stopVisibility = env.addVisibility(sync);
    stopReduced = env.addReducedMotion(sync);
    sync();
  };

  const gate = createStartGate({ env, run: create });
  gate.queue(STILL_START_DELAY_MS);

  return {
    setPaused(value) {
      isPaused = value;
      if (!disposed) sync();
    },
    update() {
      if (disposed) return;
      if (delegate !== null) {
        // Pause and fps changes do not change the picture: only new props redraw the snapshot.
        const key = JSON.stringify(getProps());
        if (key !== delegateKey) {
          delegateKey = key;
          delegate.invalidate();
        }
        return;
      }
      if (live === null) return;
      applyUniformProps(live.program.uniforms, getProps());
      if (frameId === null) render();
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      gate.dispose();
      teardown();
      if (delegate !== null) {
        delegate.dispose();
        delegate = null;
      }
    }
  };
};

const GhostFibers = ({
  lineColor = '#140E35',
  glowColor = '#3437A0',
  speed = 0.2,
  scale = 2,
  rotation = 0,
  rotationSpeed = 0.25,
  layers = 4,
  waveAmplitude = 0.015,
  waveFrequency = 3,
  waveSpeed = 0.15,
  layerSpeed = 0.08,
  twist = 0.1,
  twistFrequency = 5,
  twistSpeed = 1.2,
  lineFrequency = 5,
  lineSpacing = 2,
  lineSharpness = 16,
  glowFalloff = 10,
  glowIntensity = 1.6,
  brightness = 2,
  blueBoost = 1.25,
  vignette = 0.8,
  grain = 0.05,
  lightMode = false,
  transparent = false,
  dpr = 1,
  fps = 60,
  paused = false,
  still = false,
  onStillUnavailable = undefined,
  onAnimateUnavailable = undefined,
  className = ''
}) => {
  const containerRef = useRef(null);
  const stillRef = useRef(null);
  const animatedRef = useRef(null);
  const propsRef = useRef(null);
  const fpsRef = useRef(fps);
  const pausedRef = useRef(paused);
  const unavailableRef = useRef(onStillUnavailable);
  const animateUnavailableRef = useRef(onAnimateUnavailable);
  propsRef.current = {
    lineColor,
    glowColor,
    speed,
    scale,
    rotation,
    rotationSpeed,
    layers,
    waveAmplitude,
    waveFrequency,
    waveSpeed,
    layerSpeed,
    twist,
    twistFrequency,
    twistSpeed,
    lineFrequency,
    lineSpacing,
    lineSharpness,
    glowFalloff,
    glowIntensity,
    brightness,
    blueBoost,
    vignette,
    grain,
    lightMode
  };
  fpsRef.current = fps;
  pausedRef.current = paused;
  unavailableRef.current = onStillUnavailable;
  animateUnavailableRef.current = onAnimateUnavailable;
  const stillMode = still && transparent;

  useEffect(() => {
    const container = containerRef.current;
    if (!container) return;

    if (stillMode) {
      const controller = createStillController({
        container,
        dpr,
        getProps: () => propsRef.current,
        onUnavailable: () => unavailableRef.current?.()
      });
      stillRef.current = controller;
      return () => {
        controller.dispose();
        stillRef.current = null;
      };
    }

    const controller = createAnimatedController({
      container,
      dpr,
      transparent,
      getFps: () => fpsRef.current,
      getProps: () => propsRef.current,
      paused: pausedRef.current,
      onUnavailable: reason => animateUnavailableRef.current?.(reason)
    });
    animatedRef.current = controller;
    return () => {
      controller.dispose();
      animatedRef.current = null;
    };
  }, [dpr, transparent, stillMode]);

  useEffect(() => {
    const container = containerRef.current;
    if (!container) return;
    if (stillRef.current) {
      stillRef.current.invalidate();
      return;
    }
    if (animatedRef.current) {
      animatedRef.current.setPaused(paused);
      animatedRef.current.update();
    }
  }, [
    lineColor,
    glowColor,
    speed,
    scale,
    rotation,
    rotationSpeed,
    layers,
    waveAmplitude,
    waveFrequency,
    waveSpeed,
    layerSpeed,
    twist,
    twistFrequency,
    twistSpeed,
    lineFrequency,
    lineSpacing,
    lineSharpness,
    glowFalloff,
    glowIntensity,
    brightness,
    blueBoost,
    vignette,
    grain,
    lightMode,
    fps,
    paused,
    dpr,
    transparent,
    stillMode
  ]);

  return <div ref={containerRef} className={`ghost-fibers-container ${className}`.trim()} />;
};

export default GhostFibers;
