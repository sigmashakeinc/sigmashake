# External research — Claude research subagent

Load this ref when a run needs **external** facts from the live web. Research is **advisory**. It
does not block Phase 3 dispatch. A Phase 4 pass does not need it.

## Deep research lane

| Lane | Provider | Route | Use it for |
|---|---|---|---|
| **Deep research** | Claude subagent (`haiku`; `sonnet` if judgment is needed) | Dispatch it as a normal slice. Give it WebSearch/WebFetch and a read-only prompt. | Anything that needs the **live web**: upstream release/version truth, vendor policy (Apple/MS store, npm/PyPI), CVEs, API/SDK docs beyond the knowledge cutoff, "is this still the recommended approach", prior art. |

## Research subagent contract

- The subagent returns each fact with the source URL that it fetched.
- A fact without a URL is `UNVERIFIED`. Treat that label as literal.
- Never turn an `UNVERIFIED` claim into a confident assertion in the final report.
- Never assert an external fact from memory.
- Research answers expire. If a fetched fact goes into a durable doc, record the date with it.

## Prompt discipline

- Send the question and the repo anchors, not file bodies.
- Use read-only framing: "identify", "assess", "cite". Never "fix", "apply", or "run the tests".
- Demand citations. Repo claims cite `file:line`. External claims cite a fetched URL.

## What research cannot do

Research cannot attest a gate. It does not run the tests of this repo. It cannot see the
coverage result. A research result never replaces a command exit code.
