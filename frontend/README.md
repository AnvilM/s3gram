# Admin frontend

A small web UI for the admin API of the backend (everything except the S3 API).

It is independent of the backend in both directions:

- It shares no code, no env files, no compose network and no volumes with the backend.
- The backend does not know it exists.
- Its only link to the backend is one URL, the public main port of the `gateway` (`FRONTEND_API_UPSTREAM`).

There is no build step and no npm dependency: plain ES modules served by `nginx`.

## Run

```sh
cd frontend
cp .env.example .env        # already present; edit it if the defaults do not fit
docker compose up -d --build
```

Open <http://127.0.0.1:3000> and sign in with the master token of the backend (`IAM_MASTER_TOKEN` in `env/<env>/iam.env`).

From the repository root the same works with `docker compose -f frontend/docker-compose.yml up -d --build`.

Stop it with `docker compose down`.

## Settings

All settings are in `frontend/.env` (template: `.env.example`).

| Variable | Default | Meaning |
|---|---|---|
| `FRONTEND_BIND` | `127.0.0.1` | Host address the UI is published on. Use `0.0.0.0` to open it to the network. |
| `FRONTEND_HOST_PORT` | `3000` | Host port of the UI. |
| `FRONTEND_API_UPSTREAM` | `http://host.docker.internal:8080` | Base URL of the gateway's main port. No trailing slash and no path. |
| `FRONTEND_PROXY_TIMEOUT` | `120s` | Read and send timeout of calls to the gateway. |
| `FRONTEND_TITLE` | `Telegram S3 Admin` | Page title and header. No double quotes and no backslashes. |
| `FRONTEND_POLL_SECONDS` | `15` | Auto-refresh period of the dashboard; `0` turns it off. |
| `NGINX_ENVSUBST_FILTER` | `FRONTEND_` | Keep as is: limits the template substitution to the variables above. |

The master token is not a setting. It is typed on the sign-in page and kept in `sessionStorage`, so it disappears when the tab closes.

### Reaching the gateway

The default expects the backend stack to publish the gateway on the Docker host (it does: `GATEWAY_HOST_PORT`, 8080 by default). `host.docker.internal` is mapped to the host in `docker-compose.yml`.

Other cases:

- Gateway on another machine: `FRONTEND_API_UPSTREAM=https://gateway.example.com`.
- Different host port of the gateway: change the port in `FRONTEND_API_UPSTREAM`.
- Gateway only inside the backend's compose network: add a `docker-compose.override.yml` here that attaches the `frontend` service to that external network (for the dev stack it is `project-dev_default`) and set `FRONTEND_API_UPSTREAM=http://gateway:8080`.

The host name of the upstream must resolve when the container starts, or nginx refuses to start.

## How it works

```text
browser ──► frontend nginx ──/api/ctl/v1/*──► gateway ──► iam | tgpool | blobstore
            static files        (Authorization: Bearer <master token>, passed through)
```

- The browser only talks to the frontend's own origin, so the backend needs no CORS settings for it.
- nginx forwards `/api/ctl/v1/*` to `<FRONTEND_API_UPSTREAM>/ctl/v1/*` and nothing else; the S3 port is not involved.
- Authentication stays with the backend: the gateway checks the bearer token on every call and the UI just shows its answer. A rejected token sends the person back to the sign-in page.
- The page sends a strict `Content-Security-Policy` (same-origin scripts and styles only) and builds all dynamic content as text, never as HTML.
- If the gateway is down, API calls fail with `502 upstream_unavailable` in the shared error format.

## What the UI covers

| Page | Admin API routes |
|---|---|
| Dashboard | overview of `pool`, `storage/usage` (with its namespace counts), `access-keys` (one card each; a failing service shows its own error) |
| Access keys | `GET/POST /ctl/v1/access-keys`, `GET/PATCH/DELETE /ctl/v1/access-keys/{id}` |
| Pool › Bots | `GET /ctl/v1/pool`, `POST /pool/bots`, `GET/PATCH/DELETE /pool/bots/{id}` |
| Pool › Chats | `POST /pool/chats`, `GET/PATCH/DELETE /pool/chats/{id}` |
| Pool › Links | the links of `GET /ctl/v1/pool`, `POST /pool/chats/{id}/bots/{bot_id}/check` |
| Namespaces | `GET /storage/namespaces`, `PUT /storage/namespaces/default`, `PUT/DELETE /storage/namespaces/buckets/{bucket}`, plus the pool overview and `storage/usage` |
| Storage | `GET /storage/usage`, plus the pool overview to show bot and chat names |

Behavior worth knowing:

- The secret of a new access key is shown once, in the dialog that follows the create.
- Validation problems (`422`) are shown inside the dialog next to the field names; other errors appear as toasts.
- A chat is registered as `inbox` or `storage`; the type never changes.
- Every bot has a link to every chat; the Links tab shows health, rights and a check button.
- Deleting a bot or a chat removes it at once, with a plain confirmation; it also leaves every namespace.
- A namespace editor has four lists: upload bots, inbox chats, copy bots and storage chats; saving replaces all four. Each list offers only the chats of its type.
- Deleting the namespace of a bucket erases all objects of the bucket permanently; the confirmation says so.

## Layout

```text
Dockerfile, docker-compose.yml   image and standalone compose project
.env.example, .env               settings (.env is not committed)
nginx/default.conf.template      static files, /config.json, the /api/ctl/v1/ proxy
public/index.html                the page
public/css/app.css               styles, light and dark
public/js/app.js                 sign-in, navigation, hash router
public/js/api.js                 the admin API client, one function per route
public/js/ui.js                  DOM helpers, dialogs, forms
public/js/views/*.js             one module per page: dashboard, keys, pool, namespaces, storage
```

To change the UI, edit `public/` and run `docker compose up -d --build`.
