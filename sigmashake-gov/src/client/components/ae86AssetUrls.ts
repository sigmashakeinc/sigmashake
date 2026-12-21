/// <reference path="./ae86-assets.d.ts" />

import carUrl from "../assets/ae86/ae86-trueno.glb?url&no-inline";
import smokeUrl from "../assets/ae86/ae86-smoke.webp?url&no-inline";
import rampSound from "../assets/ae86/ae86-ramp.mp3?url&no-inline";
import type {Ae86AssetUrls} from "./ae86Scene";

export const AE86_ASSET_URLS: Ae86AssetUrls = {
	glb: carUrl,
	smoke: smokeUrl,
	rampSound,
};
