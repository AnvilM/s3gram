# Template of a decision

Create the file with `python3 tools/docscheck.py decisions new "<title>"`; it takes the next free number and writes the block below. Replace every `<...>`. Limit: 30 lines. Rules: `AGENTS.md`, section `Decisions`.

````markdown
---
status: accepted
date: YYYY-MM-DD
covers: [services/<n>/internal/<package>/<file>.go]
---
# BD-nnnn: <short title>
What: <one or two lines: the choice made>
Why: <the reason, the constraint that forced it>
Rejected: <alternative and why not>
- <another alternative and why not>
````

A superseded decision keeps its file and changes the front matter:

```yaml
status: superseded
superseded-by: BD-nnnn
```
