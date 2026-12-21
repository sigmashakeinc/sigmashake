import { startNavigation } from "../lib/start-navigation";

type Req = {
	getPendingNavigation?: (p: object) => Promise<{ url: string }>;
};

startNavigation((request) => (request as Req).getPendingNavigation?.({}));
