# Template of `MODULE.md`

Copy the block below to `backend/internal/<name>/MODULE.md`. Keep the section names and order. Write only what the code cannot say; omit a section's content with `none` when it does not apply. Limit: 150 lines. After writing, run `python3 tools/docscheck.py` from the project root; it checks the front matter, section order, limits, invariant IDs and links.

````markdown
---
module: <name>
id: <ABC>                 # invariant ID prefix, from the module table in AGENTS.md
covers: [backend/internal/<name>/**]
---
# <name>

## Purpose
2-3 lines: what the module is for and who uses it.

## Boundaries
- Owns: data and decisions that belong to this module.
- Does not own / does not know: what is deliberately left to other modules.

## Interfaces
- Routes: where they are (`api/...`) and which caller kind uses them (see `docs/shared.md`).
- For other packages: what they call and which errors they get.

## Dependencies
- Calls: module, what for.
- Called by: module, what for.

## Invariants
- <ABC>-1: one line, the rule and, if not obvious, the reason.

## Failure behavior
- <situation> -> <behavior>.

## Code map
- `<package>/<file>.go`: role.

## Topics
- `docs/<topic>.md`: one line, or `none`.
````

## Topic file

`backend/internal/<name>/docs/<topic>.md`: named after the domain, one topic, at most 300 lines, front matter:

```markdown
---
covers: [backend/internal/<name>/<package>/**]
---
# <Topic>
```
