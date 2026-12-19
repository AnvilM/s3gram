# Template of `SERVICE.md`

Copy the block below to `services/<name>/SERVICE.md`. Keep the section names and order. Write only what the code cannot say; omit a section's content with `none` when it does not apply. Limit: 150 lines. After writing, run `python3 tools/docscheck.py` from `backend/`; it checks the front matter, section order, limits, invariant IDs and links.

````markdown
---
service: <name>
id: <ABC>                 # invariant ID prefix, from the service table in AGENTS.md
port: <port>
db: <yes|none>
covers: [services/<name>/**]
---
# <name>

## Purpose
2-3 lines: what the service is for and who uses it.

## Boundaries
- Owns: data and decisions that belong to this service.
- Does not own / does not know: what is deliberately left to other services.

## Interfaces
- Published through the gateway: where the routes are (`internal/api/...`) and which caller kind uses them (see `docs/shared.md`).
- Internal (`/internal/v1/*`): who calls them.

## Dependencies
- Calls: service, what for.
- Called by: service, what for.

## Invariants
- <ABC>-1: one line, the rule and, if not obvious, the reason.

## Failure behavior
- <situation> -> <behavior>.

## Code map
- `internal/<package>/<file>.go`: role.

## Topics
- `docs/<topic>.md`: one line, or `none`.
````

## Topic file

`services/<name>/docs/<topic>.md`: named after the domain, one topic, at most 300 lines, front matter:

```markdown
---
covers: [services/<name>/internal/<package>/**]
---
# <Topic>
```
