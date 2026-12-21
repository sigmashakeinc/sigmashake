interface MipmapContext {
  generateMipmap(target: number): void;
  texParameteri(target: number, pname: number, param: number): void;
  readonly TEXTURE_MIN_FILTER: number;
  readonly TEXTURE_MAG_FILTER: number;
  readonly LINEAR: number;
}

export interface CanvasPrototypeLike {
  getContext: (contextId: string, options?: unknown) => unknown;
}

function isMipmapContext(value: unknown): value is MipmapContext {
  if (typeof value !== "object" || value === null) return false;
  const gl = value as Partial<MipmapContext>;
  return (
    typeof gl.generateMipmap === "function" &&
    typeof gl.texParameteri === "function" &&
    typeof gl.TEXTURE_MIN_FILTER === "number" &&
    typeof gl.TEXTURE_MAG_FILTER === "number" &&
    typeof gl.LINEAR === "number"
  );
}

export function patchAtlasContext(gl: MipmapContext): void {
  gl.generateMipmap = (target: number): void => {
    gl.texParameteri(target, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
    gl.texParameteri(target, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  };
}

export function loadWithAtlasGuard<T>(load: () => T, proto?: CanvasPrototypeLike): T {
  const target = proto ?? (typeof HTMLCanvasElement === "undefined" ? undefined : HTMLCanvasElement.prototype);
  if (!target) return load();
  const original = target.getContext;
  target.getContext = function (this: unknown, contextId: string, options?: unknown): unknown {
    const context = original.call(this, contextId, options);
    if (contextId === "webgl2" && isMipmapContext(context)) patchAtlasContext(context);
    return context;
  };
  try {
    return load();
  } finally {
    target.getContext = original;
  }
}
