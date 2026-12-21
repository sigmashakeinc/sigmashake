export const FACTORY_PATH = "/plugins/factory/";

export async function probeFactory(fetchImpl: typeof fetch = fetch): Promise<boolean> {
	try {
		const res = await fetchImpl(FACTORY_PATH, { credentials: "same-origin" });
		return res.ok;
	} catch {
		return false;
	}
}
