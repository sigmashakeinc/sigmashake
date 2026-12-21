export interface SseResume {
  note(ev: Event): void;
  url(): string;
  reset(): void;
}

export function createSseResume(baseUrl: string): SseResume {
  let last = "";
  return {
    note(ev) {
      const id = (ev as MessageEvent).lastEventId;
      if (typeof id === "string" && id !== "") last = id;
    },
    url() {
      if (last === "") return baseUrl;
      const sep = baseUrl.includes("?") ? "&" : "?";
      return `${baseUrl}${sep}last_event_id=${encodeURIComponent(last)}`;
    },
    reset() {
      last = "";
    },
  };
}
