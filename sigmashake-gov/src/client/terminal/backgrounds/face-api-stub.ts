const UNAVAILABLE = "face-api.js is not part of the SSG terminal build.";

function unavailable(): Promise<never> {
  return Promise.reject(new Error(UNAVAILABLE));
}

const net = { loadFromUri: unavailable };

export const nets = {
  tinyFaceDetector: net,
  faceLandmark68TinyNet: net,
};

export class TinyFaceDetectorOptions {
  readonly options: Record<string, unknown>;

  constructor(options: Record<string, unknown> = {}) {
    this.options = options;
  }
}

export function detectSingleFace(
  _input?: unknown,
  _options?: unknown,
): { withFaceLandmarks: () => Promise<never> } {
  return { withFaceLandmarks: unavailable };
}
