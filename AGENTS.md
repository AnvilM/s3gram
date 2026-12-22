# Backend: agent guide

Backend: independent Go services (including the nginx `gateway`) `postgres` and `redis`.
Every service is its own Go module with its own DB role and database, its own env file and its own Dockerfiles.
There is no shared code between services; services talk to each other over HTTP, plus the Redis streams `pool.events` and `blob.events`.
Run, build and env instructions for people: `README.md`.

## Layout

```
AGENTS.md                      this file
docs/project.md                what the system is for: scope, services, data flows
docs/shared.md                 conventions common to all services (errors, identity headers, outbox, events, wake-up signals, clients, management routes, copied code)
docs/service-template.md       template of SERVICE.md
docs/decision-template.md      template of a decision file
docs/decisions/BD-nnnn.md      why a choice was made over its alternatives; one file per decision
docs/decisions/INDEX.md        generated list of decisions; never edited by hand
tools/docscheck.py             documentation checker; see "Documentation checker"
services/<name>/SERVICE.md     the one document every service has; always read first
services/<name>/docs/<topic>.md  deep topics of a complex domain; read on demand
env/<env>.example/<name>.env   per-service configuration templates (copied to the uncommitted env/dev and env/prod)
```

## Services

`ID` is the prefix of the service's invariant IDs. "Calls" lists outbound HTTP dependencies.

| Service | Port | DB | ID | Calls | Role |
|---|---|---|---|---|---|
| gateway | 8080 | none | GWY | iam, s3, tgpool, blobstore (routing) | the only published service; nginx, routing, S3 endpoint, trusted identity headers |
| tgpool | 8082 | yes | TGP | none | the only service that talks to Telegram; registry of bots and chats |
| blobstore | 8083 | yes | BLB | tgpool | blobs: chunking, encryption, stored files and their forwarded copies, namespaces, replicator, packing |
| s3 | 8084 | yes | OBJ | blobstore | S3 protocol and the catalog of buckets and objects |
| iam | 8085 | yes | IAM | none | access keys, SigV4 verification, master token, coarse permissions |

The port is that of the main server. `s3` also listens on 8086, which serves only its management routes.

## Reading order

1. This file. For a task that adds or reshapes a service, or when the purpose of the system is unclear, also `docs/project.md`.
2. `services/<name>/SERVICE.md` of the service you work on.
3. A topic file from the `Topics` section of that `SERVICE.md`, only if the task needs it.
4. The code. For a cross-service task, also the `SERVICE.md` of each service it touches.

`docs/shared.md` is read when the task touches errors, identity headers, outbox, events, wake-up signals, outbound clients, management routes or copied code.

- Before changing code run `python3 tools/docscheck.py affected <file...>` with the files you will change, and read every `docs/decisions/BD-nnnn.md` it lists. A change must not contradict an accepted decision.

## Where each fact lives

| Fact | Source of truth |
|---|---|
| Routes and auth per route | `services/<name>/internal/api/*.go` (gateway: `default.conf.template`, `snippets/`) |
| Request and response shapes, field meaning | types in `internal/domain/` (or the package that owns them) and their Go comments |
| Validation rules | `internal/validate/` or the service code, with Go comments |
| Environment variables | `internal/config/config.go`, `env/<env>/<name>.env` |
| Database schema | `internal/migrations/*.sql` |
| What a service is for, boundaries, invariants, failure behavior | `services/<name>/SERVICE.md` |
| Behavior of a complex domain | `services/<name>/docs/<topic>.md` |
| Errors, identity headers, outbox, events, wake-up signals, retries, management route rules, copied code | `docs/shared.md` |
| Why a choice was made, the alternatives rejected | `docs/decisions/BD-nnnn.md` |

A fact is written in exactly one place. Everything else links to it.

## Documentation rules

- Documentation holds what the code cannot say: purpose, boundaries, invariants and their reasons, cross-service behavior, failure behavior. It never restates routes, field tables, validation lists, env tables or DB columns.
- Each service has `SERVICE.md` (at most 150 lines) built from `docs/service-template.md`. Its front matter holds `service`, `id`, `port`, `db`, `covers`.
- Topic files live in `services/<name>/docs/` and are named after the domain (`merge-chain.md`, `java-catalog.md`). Each covers one topic, has `covers` in front matter, has at most 300 lines, and is listed in the `Topics` section of `SERVICE.md`. Names such as `api.md`, `models.md` and `overview.md` are not used.
- Headings are named, never numbered. There is no manual table of contents. Links point to files and heading anchors.
- Invariants are one line each, with a stable ID `<ID>-<n>` (for example `LIC-3`), defined only in the `Invariants` section of the owning `SERVICE.md`. IDs are never renumbered or reused; a removed invariant leaves its number unused.
- The code that enforces an invariant carries a comment `// INV LIC-3` at the enforcement point.
- One fact per line. Prefer lists to tables with long cells. No curl examples, no full JSON bodies. No history, no "was/now" wording: documents describe the current state only; history belongs to git.
- Decision files are the one place for rejected alternatives. They give the reason for the current state, not a change log; see `Decisions`.
- Language: documentation is written in English. Identifiers, paths, headers and error codes are written exactly as in the code.
- Paths in documents are relative to the repository `backend/` directory or relative links.

## Decisions

A decision records why a choice was made over its alternatives, so that nobody, human or agent, undoes it without knowing the reason. Behavior stays in `SERVICE.md` and topic files; a decision holds only the reason and the rejected alternatives.

Write a decision only when all three hold:
- There was a real alternative that another reader could reasonably pick instead.
- The reason is not visible in the code and does not fit in the reason of one invariant line.
- Someone who does not know the reason would likely "fix" it and break something.

Never a decision: refactoring, validation, a field, an env variable, a column, naming, a choice with no real alternative, a reason that fits in one invariant line (write it there). Most tasks create none.

How to record:
- One file per decision, `docs/decisions/BD-nnnn.md`, at most 30 lines, format in `docs/decision-template.md`. Create it with `python3 tools/docscheck.py decisions new "<title>"`; never pick the number yourself. Numbers are never reused and files are never deleted.
- `covers` lists the narrowest files that would break if the decision were undone, never `services/<n>/**`. `affected` finds the decision through it.
- Cite the decision in the invariant or topic line that depends on it, as `LIB-11: ... (BD-nnnn)`. Do not copy its text into `SERVICE.md`.
- To change a decision write a new one, and set `status: superseded` and `superseded-by: BD-nnnn` in the old one. `affected` does not list superseded decisions.
- Run `python3 tools/docscheck.py decisions` after adding or changing a decision file, then `python3 tools/docscheck.py`.

Rules for agents:
- Never invent a `Why`. Take it from the task, from the user's words, or from a constraint you can point to in the code. If you have none, do not create the file: put a proposal (title, What, Rejected, Why unknown) under `Decision proposals` in the final summary and ask.
- If a change contradicts an accepted decision, do not make it silently: report the decision under `Conflicts` in the final summary and stop, or propose a superseding decision.

## Documentation checker

`python3 tools/docscheck.py` checks the mechanical rules of this guide and exits with 1 on errors; run it from `backend/`, Python 3.9+, no dependencies. It checks:

- front matter of every `SERVICE.md` and topic file, `id`, `port`, `db` against the table above, `covers` globs that match no file;
- line limits, section names and order of `SERVICE.md`, the `Topics` list against the files in `docs/`, forbidden topic names;
- invariant IDs: prefix, duplicates, every `// INV` comment in code against `Invariants` of the owning service; a warning when an invariant has no `// INV` comment;
- paths in `Code map`, relative links and heading anchors, numbered headings;
- decisions: file name, front matter, `What`/`Why`/`Rejected` present and not placeholders, 30-line limit, `covers` match files, `superseded-by` targets, every `BD-nnnn` cited in documents exists, `INDEX.md` is up to date; a warning when `covers` is a whole service or more than 3 accepted decisions cover the same files.

It does not judge content: whether a fact belongs in the documentation, whether it is correct and current, English, one fact per line, no history. That stays your decision.

`python3 tools/docscheck.py affected [file...]` lists the documents whose `covers` match the files, accepted decisions included; without arguments it takes the files changed in git.

`python3 tools/docscheck.py decisions` regenerates `docs/decisions/INDEX.md`; `python3 tools/docscheck.py decisions new "<title>"` creates the next decision file.

Do not check the mechanical rules by hand; run the tool. Fix every error before finishing a task that touched documentation or invariants.

## Updating documentation

After every code change run `python3 tools/docscheck.py affected` and decide, for each document it lists, whether the change needs a documentation update (table below).

| Change | Update |
|---|---|
| An invariant or rule added, changed or removed | its line in `SERVICE.md` and the `// INV` comment in code |
| New outbound dependency or change of data ownership | `Boundaries` and `Dependencies` of `SERVICE.md`, the `Calls` column above |
| Failure behavior | `Failure behavior` of `SERVICE.md` |
| File added, removed or changed role | `Code map` of `SERVICE.md` |
| Behavior described in a topic file | that topic file |
| Cross-service convention | `docs/shared.md` |
| A choice that meets the threshold in `Decisions` | a decision file, and its `BD-nnnn` in the line of the invariant or topic that depends on it |
| Anything else: refactoring, validation tweaks, new field, env variable or column | no documentation change |

"No documentation change" is the normal outcome of most changes.

How to edit: change only the affected lines. Do not reformat, reorder or regenerate a file. If a file exceeds its line limit after the change, split it by topic.

After editing documents, or adding, removing or moving a `// INV` comment, run `python3 tools/docscheck.py` and fix what it reports.

When a change adds or removes a service, follow `Creating a service` and update the table above, `docker-compose.*.yml`, `env/` and `services/<name>/SERVICE.md`; then run `python3 tools/docscheck.py`.

## Creating a service

For a new service. Start from `docs/project.md` and use `services/iam` as the reference.

1. Create in `services/<name>`:
   - `go.mod` with module path `project/<name>`;
   - `.air.toml`, `Dockerfile.dev`, `Dockerfile.prod`, `.dockerignore`, `.gitignore`;
   - `cmd/<name>/main.go`, with the `healthcheck` argument;
   - `internal/config`, `internal/platform` (copied), `internal/api`, `internal/service`, `internal/repo`, `internal/migrations`.
2. Pick a port that no row of the table above uses and use it in the config default, `EXPOSE`, the compose healthcheck and the table of this file.
3. With a database: add the name to `POSTGRES_SERVICES` and `DB_PASSWORD_<NAME>` in `env/dev.example/postgres.env` and `env/prod.example/postgres.env`, and write `<NAME>_DATABASE_URL`. Without a database (`db: none`): no `internal/repo`, `internal/migrations`, database variables, `depends_on: postgres` or database check in `/healthz`.
4. Add the service to `docker-compose.dev.yml` and `docker-compose.prod.yml`. A service publishes no port; only `gateway` does. A route in the gateway is added only when the service must be reachable from outside.
5. Create `env/dev.example/<name>.env` and `env/prod.example/<name>.env` with the same variables and comments; secrets are `CHANGE_ME` in the prod example, and `internal/config/config.go` rejects `CHANGE_ME` for every secret variable in every environment. A service has no behavior that depends on the environment: dev and prod differ only in env values.
6. Write `services/<name>/SERVICE.md` from `docs/service-template.md` and add the row to the table of this file. Add the role of the service to the table and the sections of `docs/project.md`, and keep its facts in `SERVICE.md` (and topic files).
7. Commit `go.mod` and `go.sum`; run the checks below.

## Checks before finishing a task

All of them pass, or the failure is reported with its output; a check that cannot run is reported, never skipped silently.
- `python3 tools/docscheck.py` from `backend/`.
- In every changed service, from its directory (or through the `docker run` form in `README.md`): `gofmt -l .` prints nothing, `go vet ./...`, `go test ./...`.
- A changed Dockerfile or compose file: `docker compose --env-file env/dev.example/compose.env -f docker-compose.dev.yml config` succeeds, and the changed service builds with `docker build -f services/<name>/Dockerfile.prod services/<name>`.
- A new or changed service: `docker compose ... up --build` brings it to a healthy state.
- Nothing in the task may need real Telegram, real S3 clients on the internet or a paid service; tests run offline, with a fake Bot API (an `httptest` server) in place of Telegram.

## Code conventions

- Go 1.25, standard library first: `net/http` with `ServeMux` method patterns, `log/slog`, `pgx/v5`, `goose`. A new dependency needs a reason that the standard library cannot meet.
- Layers: `internal/api` decodes and encodes, `internal/service` holds the rules, `internal/repo` holds SQL, `internal/clients/<service>` calls other services, `internal/config` reads the environment through `internal/platform/envcfg`. Handlers return errors through `httpx.Handle`.
- Bodies that can be large are streams (`io.Reader`); nothing reads an unbounded body into memory. Every buffer has a bound.
- A `context.Context` is passed down from the request; outbound calls have timeouts from the config.
- Errors are wrapped with `%w`; a secret never reaches an error text ([docs/shared.md](docs/shared.md#secrets)).
- Tests live next to the code. Prefer a fake (an `httptest` server, an in-memory driver) to a mock. A test that needs Postgres reads `<SERVICE>_TEST_DATABASE_URL` and skips when it is unset.

## When to stop and ask the owner

- A change contradicts an accepted decision, or a decision needs a `Why` that nobody has given (see `Decisions`).
- A step needs something only the owner has: a bot token, a chat id, the master key, a production secret, a host. Running the compose stack needs a real test bot, so an agent can validate it only with `docker compose config` and image builds.
- The task needs a choice that `docs/project.md` lists as an open point and that changes behavior (for example the Telegram kind of storage chats).
- The code and `docs/project.md` disagree and the right one is not obvious.

State the question, the options and what the task blocks; continue with the parts that do not depend on the answer.

## Working rules

- Services never import each other. Cross-service calls go through `internal/clients/<service>` of the caller.
- Copied packages (`internal/platform/*`, `internal/clients/*`) are changed in every copy; `docs/shared.md` explains how to find copies.
- `go.sum` is committed; images build from it as is. Dependencies are updated per service: `go get <module>@<version> && go mod tidy`, then commit `go.mod` and `go.sum`.
- The use of any language other than English is prohibited. English only.