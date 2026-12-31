# S3Gram: agent guide

One image `s3gram` runs an nginx (the `gateway` module) and one Go binary `s3gram` (module `s3gram` in `backend/`) under s6-overlay; the database is one external PostgreSQL.
Only nginx listens outside the container. `frontend/` is a separate image.
The deployment is a single instance (BD-0024). `frontend/` has its own guide.
Run, build and env instructions for people: `README.md`.

```
s3gram container
S3 client -> nginx:8090 -+- auth_request -> 127.0.0.1:9000 (/internal/v1/auth/s3)
                         +- proxy        -> 127.0.0.1:9001 (S3 protocol)
Web UI    -> nginx:8080 -+- auth_request -> 127.0.0.1:9000 (/internal/v1/auth/master)
                         +- proxy        -> 127.0.0.1:9000 (/ctl/v1/{iam,pool,storage,s3})
binary -> external PostgreSQL, Telegram Bot API
```

## Layout

```
AGENTS.md                      this file
Dockerfile, Dockerfile.dev     image "s3gram"; the second one has hot reload
docker-compose*.yml            production and development stacks, one service each
docker/rootfs/                 s6 service definitions
docker/rootfs-dev/             development override of the s3gram service
.github/workflows/             checks and image publishing
backend/cmd/s3gram/            healthcheck sub-command, signal context, app.Run
backend/internal/app/          construction, HTTP servers, workers, shutdown
backend/internal/config/       the only config loader
backend/internal/migrations/   the database schema
backend/internal/platform/     db, envcfg, health, httpx, listen, wake; imports no module
backend/internal/<module>/MODULE.md      the one document every module has; always read first
backend/internal/<module>/docs/<topic>.md  deep topics of a complex domain; read on demand
gateway/                       nginx template, snippets, MODULE.md, docs/
env/.example/                  app.env, compose.env (copied to the uncommitted env/ and env/.local/)
docs/project.md                what the system is for: scope, modules, data flows
docs/shared.md                 conventions common to all modules
docs/module-template.md        template of MODULE.md
docs/decision-template.md      template of a decision file
docs/decisions/BD-nnnn.md      why a choice was made over its alternatives; one file per decision
docs/decisions/INDEX.md        generated list of decisions; never edited by hand
tools/docscheck.py             documentation checker; see "Documentation checker"
```

## Modules

`ID` is the prefix of the module's invariant IDs. "Imports" lists the other modules it may use.

| Module | ID | Imports | Role |
|---|---|---|---|
| gateway | GWY | none | the only listener reachable from outside the container; nginx, routing, S3 endpoint, trusted identity headers |
| tgpool | TGP | none | the only module that talks to Telegram; registry of bots and chats |
| blobstore | BLB | tgpool | blobs: chunking, encryption, stored files and their forwarded copies, placement, replicator, packing |
| s3 | OBJ | blobstore | S3 protocol and the catalog of buckets and objects |
| iam | IAM | none | access keys, SigV4 verification, master token, coarse permissions |

- `s3` calls `blobstore`, and `blobstore` calls `tgpool`, through an interface declared in the caller's `service` package.
- `tgpool` reports registry changes through a callback that `app` sets.
- Each module queries its own tables. The single exception: `s3/repo` may read `blobs.availability`.

| Listener | Serves |
|---|---|
| `127.0.0.1:9000` | `GET /healthz`, `/internal/v1/auth/*`, `/ctl/v1/{iam,pool,storage,s3}` |
| `127.0.0.1:9001` | the S3 protocol only |

## Reading order

1. This file. For a task that adds or reshapes a module, or when the purpose of the system is unclear, also `docs/project.md`.
2. `MODULE.md` of the module you work on.
3. A topic file from the `Topics` section of that `MODULE.md`, only if the task needs it.
4. The code. For a task across modules, also the `MODULE.md` of each module it touches.

`docs/shared.md` is read when the task touches errors, identity headers, secrets, startup, calls between modules, wake-up signals or management routes.

- Before changing code run `python3 tools/docscheck.py affected <file...>` with the files you will change, and read every `docs/decisions/BD-nnnn.md` it lists. A change must not contradict a decision.

## Where each fact lives

| Fact | Source of truth |
|---|---|
| Routes and auth per route | `backend/internal/<module>/api/*.go` (gateway: `default.conf.template`, `snippets/`) |
| Request and response shapes, field meaning | types in the package that owns them and their Go comments |
| Validation rules | the service code, with Go comments |
| Environment variables | `backend/internal/config/config.go`, `gateway/default.conf.template` (`GATEWAY_*`), `env/.example/app.env` |
| Processes of the container and their order | `docker/rootfs/` |
| Database schema | `backend/internal/migrations/*.sql` |
| What a module is for, boundaries, invariants, failure behavior | its `MODULE.md` |
| Behavior of a complex domain | `docs/<topic>.md` of the module |
| Errors, identity headers, secrets, startup, module calls, wake-up signals, management route rules | `docs/shared.md` |
| Why a choice was made, the alternatives rejected | `docs/decisions/BD-nnnn.md` |

A fact is written in exactly one place. Everything else links to it.

## Documentation rules

- Documentation holds what the code cannot say: purpose, boundaries, invariants and their reasons, behavior across modules, failure behavior. It never restates routes, field tables, validation lists, env tables or DB columns.
- Each module has `MODULE.md` (at most 150 lines) built from `docs/module-template.md`. Its front matter holds `module`, `id`, `covers`.
- Topic files live in the `docs/` folder of the module and are named after the domain (`merge-chain.md`, `java-catalog.md`). Each covers one topic, has `covers` in front matter, has at most 300 lines, and is listed in the `Topics` section of `MODULE.md`. Names such as `api.md`, `models.md` and `overview.md` are not used.
- Headings are named, never numbered. There is no manual table of contents. Links point to files and heading anchors.
- Invariants are one line each, with a stable ID `<ID>-<n>` (for example `LIC-3`), defined only in the `Invariants` section of the owning `MODULE.md`. IDs are never renumbered or reused; a removed invariant leaves its number unused.
- The code that enforces an invariant carries a comment `// INV LIC-3` at the enforcement point.
- One fact per line. Prefer lists to tables with long cells. No curl examples, no full JSON bodies. No history, no "was/now" wording: documents describe the current state only; history belongs to git.
- Decision files are the one place for rejected alternatives. They give the reason for the current state, not a change log; see `Decisions`.
- Language: documentation is written in English. Identifiers, paths, headers and error codes are written exactly as in the code.
- Paths in documents are relative to the project root, to the module folder in a `Code map`, or relative links.

## Decisions

A decision records why a choice was made over its alternatives, so that nobody, human or agent, undoes it without knowing the reason. Behavior stays in `MODULE.md` and topic files; a decision holds only the reason and the rejected alternatives.

Write a decision only when all three hold:
- There was a real alternative that another reader could reasonably pick instead.
- The reason is not visible in the code and does not fit in the reason of one invariant line.
- Someone who does not know the reason would likely "fix" it and break something.

Never a decision: refactoring, validation, a field, an env variable, a column, naming, a choice with no real alternative, a reason that fits in one invariant line (write it there). Most tasks create none.

How to record:
- One file per decision, `docs/decisions/BD-nnnn.md`, at most 30 lines, format in `docs/decision-template.md`. Create it with `python3 tools/docscheck.py decisions new "<title>"`; never pick the number yourself. Numbers are never reused.
- `covers` lists the narrowest files that would break if the decision were undone, never a whole module. `affected` finds the decision through it.
- Cite the decision in the invariant or topic line that depends on it, as `LIB-11: ... (BD-nnnn)`. Do not copy its text into `MODULE.md`.
- Decisions describe the current system: when one stops holding, edit it, or delete it together with the references to it.
- Run `python3 tools/docscheck.py decisions` after adding or changing a decision file, then `python3 tools/docscheck.py`.

Rules for agents:
- Never invent a `Why`. Take it from the task, from the user's words, or from a constraint you can point to in the code. If you have none, do not create the file: put a proposal (title, What, Rejected, Why unknown) under `Decision proposals` in the final summary and ask.
- If a change contradicts a decision, do not make it silently: report the decision under `Conflicts` in the final summary and stop, or propose the new decision.

## Documentation checker

`python3 tools/docscheck.py` checks the mechanical rules of this guide and exits with 1 on errors; Python 3.9+, no dependencies. It checks:

- front matter of every `MODULE.md` and topic file, `module` and `id` against the table above, `covers` globs that match no file;
- line limits, section names and order of `MODULE.md`, the `Topics` list against the files in `docs/`, forbidden topic names;
- invariant IDs: prefix, duplicates, every `INV` comment in code against `Invariants` of the owning module; a warning when an invariant has no `INV` comment;
- paths in `Code map`, relative links and heading anchors, numbered headings;
- decisions: file name, front matter, `What`/`Why`/`Rejected` present and not placeholders, 30-line limit, `covers` match files, every `BD-nnnn` cited in documents exists, `INDEX.md` is up to date; a warning when `covers` is a whole module or more than 3 decisions cover the same files.

It does not judge content: whether a fact belongs in the documentation, whether it is correct and current, English, one fact per line, no history. That stays your decision.

`python3 tools/docscheck.py affected [file...]` lists the documents whose `covers` match the files, decisions included; without arguments it takes the files changed in git.

`python3 tools/docscheck.py decisions` regenerates `docs/decisions/INDEX.md`; `python3 tools/docscheck.py decisions new "<title>"` creates the next decision file.

Do not check the mechanical rules by hand; run the tool. Fix every error before finishing a task that touched documentation or invariants.

## Updating documentation

After every code change run `python3 tools/docscheck.py affected` and decide, for each document it lists, whether the change needs a documentation update (table below).

| Change | Update |
|---|---|
| An invariant or rule added, changed or removed | its line in `MODULE.md` and the `INV` comment in code |
| New dependency or change of data ownership | `Boundaries` and `Dependencies` of `MODULE.md`, the `Imports` column above |
| Failure behavior | `Failure behavior` of `MODULE.md` |
| File added, removed or changed role | `Code map` of `MODULE.md` |
| Behavior described in a topic file | that topic file |
| Convention across modules | `docs/shared.md` |
| A choice that meets the threshold in `Decisions` | a decision file, and its `BD-nnnn` in the line of the invariant or topic that depends on it |
| Anything else: refactoring, validation tweaks, new field, env variable or column | no documentation change |

"No documentation change" is the normal outcome of most changes.

How to edit: change only the affected lines. Do not reformat, reorder or regenerate a file. If a file exceeds its line limit after the change, split it by topic.

After editing documents, or adding, removing or moving an `INV` comment, run `python3 tools/docscheck.py` and fix what it reports.

## Creating a module

For a new domain. Start from `docs/project.md` and use `backend/internal/iam` as the reference.

1. Create `backend/internal/<name>` with the packages it needs: `api` (with `Register(mux *http.ServeMux)`), `service`, `repo`.
2. Add its tables to the migration and its variables to `backend/internal/config` and to `env/.example/app.env` with a comment; secrets are `CHANGE_ME` in the example, and the config rejects `CHANGE_ME` for every secret.
3. Wire it in `backend/internal/app`. A location in `gateway/default.conf.template` is added only when the module must be reachable from outside.
4. Write `MODULE.md` from `docs/module-template.md`, add the row to the table of this file, and add its role to `docs/project.md`.

## Checks before finishing a task

All of them pass, or the failure is reported with its output; a check that cannot run is reported, never skipped silently.
- `python3 tools/docscheck.py`.
- In `backend/`: `gofmt -l .` prints nothing, `go vet ./...`, `go test ./...`.
- A changed Dockerfile or compose file: with the examples copied to `env/` and `env/.local/` where those files are missing, `docker compose --env-file env/compose.env config` and `docker compose --env-file env/.local/compose.env -f docker-compose.dev.yml config` succeed, and the image builds with `docker build .`.
- Nothing in the task may need real Telegram, real S3 clients on the internet or a paid service; tests run offline, with a fake Bot API (an `httptest` server) in place of Telegram.

## Code conventions

- Go 1.25, standard library first: `net/http` with `ServeMux` method patterns, `log/slog`, `pgx/v5`, `goose`. A new dependency needs a reason that the standard library cannot meet.
- Layers: `api` decodes and encodes, `service` holds the rules, `repo` holds SQL; `config` reads the environment through `platform/envcfg`. Handlers return errors through `httpx.Handle`.
- Bodies that can be large are streams (`io.Reader`); nothing reads an unbounded body into memory. Every buffer has a bound.
- A `context.Context` is passed down from the request; calls to Telegram have timeouts from the config.
- Errors are wrapped with `%w`; a secret never reaches an error text ([docs/shared.md](docs/shared.md#secrets)).
- Tests live next to the code. Prefer a fake (an `httptest` server, an in-memory driver) to a mock. A test that needs Postgres reads `TEST_DATABASE_URL` and skips when it is unset.
- `go.sum` is committed; images build from it as is. Dependencies are updated with `go get <module>@<version> && go mod tidy` in `backend/`.

## When to stop and ask the owner

- A change contradicts a decision, or a decision needs a `Why` that nobody has given (see `Decisions`).
- A step needs something only the owner has: a bot token, a chat id, the master key, a production secret, a host. Running the compose stack needs a database and a real test bot, so an agent can validate it only with `docker compose config` and image builds.
- The task needs a choice that `docs/project.md` lists as an open point and that changes behavior (for example the Telegram kind of storage chats).
- The code and `docs/project.md` disagree and the right one is not obvious.

State the question, the options and what the task blocks; continue with the parts that do not depend on the answer.

## Working rules

- Module boundaries are those of [Modules](#modules).
- The use of any language other than English is prohibited. English only.
