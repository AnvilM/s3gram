// Client of the admin API of the gateway. Every call goes to /api/admin/v1/..., which the frontend's own
// nginx forwards to the gateway. The master token is sent as a bearer token on every call.

const BASE = '/api';
const TOKEN_KEY = 'admin.master-token';

/** Runtime settings from /config.json (written by nginx from the env file). */
export const config = { title: 'Telegram S3 Admin', pollSeconds: 0 };

export async function loadConfig() {
  try {
    const res = await fetch('/config.json', { cache: 'no-store' });
    if (res.ok) Object.assign(config, await res.json());
  } catch {
    // The defaults above stay in force.
  }
}

/** The master token lives in sessionStorage: it is dropped when the tab closes. */
export const session = {
  get token() {
    try {
      return sessionStorage.getItem(TOKEN_KEY) || '';
    } catch {
      return '';
    }
  },
  set(token) {
    try {
      sessionStorage.setItem(TOKEN_KEY, token);
    } catch {
      /* storage unavailable: the user signs in again on reload */
    }
  },
  clear() {
    try {
      sessionStorage.removeItem(TOKEN_KEY);
    } catch {
      /* nothing to clear */
    }
  },
};

/** An error answer of the API: the shared envelope {error: {code, message, details}}. */
export class ApiError extends Error {
  constructor(status, code, message, details) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.details = details;
  }
}

let onUnauthorized = () => {};
/** Registers what happens when the gateway rejects the token of a signed-in session. */
export function setUnauthorizedHandler(fn) {
  onUnauthorized = fn;
}

function buildUrl(path, query) {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query || {})) {
    if (value === undefined || value === null || value === '') continue;
    for (const v of Array.isArray(value) ? value : [value]) params.append(key, String(v));
  }
  const qs = params.toString();
  return BASE + path + (qs ? '?' + qs : '');
}

async function request(method, path, { query, body, token, quiet401 = false } = {}) {
  const headers = { Accept: 'application/json', Authorization: 'Bearer ' + (token ?? session.token) };
  let payload;
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json';
    payload = JSON.stringify(body);
  }
  let res;
  try {
    res = await fetch(buildUrl(path, query), { method, headers, body: payload, cache: 'no-store' });
  } catch {
    throw new ApiError(0, 'network', 'cannot reach the frontend server');
  }
  if (res.status === 204) return null;
  const text = await res.text();
  let data = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      /* not JSON: handled below */
    }
  }
  if (!res.ok) {
    const e = data && data.error;
    const err = new ApiError(res.status, (e && e.code) || 'http_' + res.status, (e && e.message) || res.statusText || 'request failed', e ? e.details : null);
    if (res.status === 401 && !quiet401) onUnauthorized();
    throw err;
  }
  return data;
}

const enc = encodeURIComponent;

/** Checks a token by calling an admin route; resolves when the gateway accepts it. */
export function verifyToken(token) {
  return request('GET', '/admin/v1/access-keys', { token, quiet401: true });
}

// ---- iam: access keys (/admin/v1/access-keys) ----
export const keys = {
  list: () => request('GET', '/admin/v1/access-keys'),
  get: (id) => request('GET', `/admin/v1/access-keys/${enc(id)}`),
  create: (body) => request('POST', '/admin/v1/access-keys', { body }),
  patch: (id, body) => request('PATCH', `/admin/v1/access-keys/${enc(id)}`, { body }),
  remove: (id) => request('DELETE', `/admin/v1/access-keys/${enc(id)}`),
};

// ---- tgpool: bots, chats and links of the pool (/admin/v1/pool) ----
export const pool = {
  overview: (includeDeleted = false) =>
    request('GET', '/admin/v1/pool', { query: includeDeleted ? { include_deleted: 'true' } : {} }),
  createBot: (body) => request('POST', '/admin/v1/pool/bots', { body }),
  getBot: (id) => request('GET', `/admin/v1/pool/bots/${enc(id)}`),
  patchBot: (id, body) => request('PATCH', `/admin/v1/pool/bots/${enc(id)}`, { body }),
  deleteBot: (id) => request('DELETE', `/admin/v1/pool/bots/${enc(id)}`),
  createChat: (body) => request('POST', '/admin/v1/pool/chats', { body }),
  getChat: (id) => request('GET', `/admin/v1/pool/chats/${enc(id)}`),
  patchChat: (id, body) => request('PATCH', `/admin/v1/pool/chats/${enc(id)}`, { body }),
  deleteChat: (id) => request('DELETE', `/admin/v1/pool/chats/${enc(id)}`),
  putLink: (botId, chatId, body) => request('PUT', `/admin/v1/pool/links/${enc(botId)}/${enc(chatId)}`, { body }),
  deleteLink: (botId, chatId) => request('DELETE', `/admin/v1/pool/links/${enc(botId)}/${enc(chatId)}`),
  probe: () => request('POST', '/admin/v1/pool/probe'),
  /** avoid is a list of "<bot id>:<chat id>" strings. */
  plan: ({ purpose, pool: poolName, avoid }) =>
    request('GET', '/admin/v1/pool/plan', { query: { purpose, pool: poolName, avoid } }),
};

// ---- recovery: snapshots (/admin/v1/recovery) ----
export const recovery = {
  status: () => request('GET', '/admin/v1/recovery/status'),
  list: (limit) => request('GET', '/admin/v1/recovery/snapshots', { query: { limit } }),
  start: () => request('POST', '/admin/v1/recovery/snapshots'),
};

// ---- blobstore: usage of the stored files (/admin/v1/storage) ----
export const storage = {
  usage: () => request('GET', '/admin/v1/storage/usage'),
};
