# Template of a decision

Create the file with `python3 tools/docscheck.py decisions new "<title>"`; it takes the next free number and writes the block below. Replace every `<...>`. Limit: 30 lines. Rules: `AGENTS.md`, section `Decisions`.

````markdown
---
date: YYYY-MM-DD
covers: [backend/internal/<module>/<package>/<file>.go]
---
# BD-nnnn: <short title>
What: <one or two lines: the choice made>
Why: <the reason, the constraint that forced it>
Rejected: <alternative and why not>
- <another alternative and why not>
````
