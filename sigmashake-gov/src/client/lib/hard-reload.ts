async function purgeCaches(): Promise<void> {
	try {
		if (typeof caches === "undefined" || typeof caches.keys !== "function") {
			return;
		}
		const keys = await caches.keys();
		await Promise.all(keys.map((k) => caches.delete(k)));
	} catch {
	}
}

async function unregisterServiceWorkers(): Promise<void> {
	try {
		const sw = navigator?.serviceWorker;
		if (!sw || typeof sw.getRegistrations !== "function") return;
		const regs = await sw.getRegistrations();
		await Promise.all(regs.map((r) => r.unregister()));
	} catch {
	}
}

export async function hardReload(): Promise<void> {
	await Promise.allSettled([purgeCaches(), unregisterServiceWorkers()]);
	try {
		window.location.reload();
	} catch {
	}
}
