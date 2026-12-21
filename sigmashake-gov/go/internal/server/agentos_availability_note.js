const config = window.__SSG_PLUGIN_CONFIG__ || {};
const NOTE_ID = "availability-note";

function govUrl(path) {
  const port = config.port ? `:${config.port}` : "";
  return `${location.protocol}//${location.hostname}${port}${path}`;
}

function timeoutSignal() {
  return typeof AbortSignal !== "undefined" && AbortSignal.timeout
    ? AbortSignal.timeout(4000)
    : undefined;
}

async function fetchRow() {
  if (!config.token) return null;
  try {
    const response = await fetch(govUrl("/api/json/agentic/availability"), {
      cache: "no-store",
      headers: { "X-SigmaShake-Token": config.token },
      signal: timeoutSignal(),
    });
    if (!response.ok) return null;
    const body = await response.json();
    return (body.plugins || []).find((p) => p.id === "agent-os") || null;
  } catch {
    return null;
  }
}

function showNote(row) {
  if (document.getElementById(NOTE_ID)) return;
  const note = document.createElement("section");
  note.id = NOTE_ID;
  note.className = "callout";
  note.setAttribute("role", "status");
  const title = document.createElement("p");
  const strong = document.createElement("strong");
  strong.textContent = "Agent OS is not available in this install.";
  title.append(strong);
  const reason = document.createElement("p");
  reason.textContent = row.reason ? `Reason: ${row.reason}.` : "";
  note.append(title);
  if (row.reason) note.append(reason);
  const header = document.querySelector("header");
  if (header && header.parentNode) header.parentNode.insertBefore(note, header.nextSibling);
  else document.body.prepend(note);
}

fetchRow().then((row) => {
  if (row && row.state === "not-available") showNote(row);
});
