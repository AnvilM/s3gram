// Entry point: sign-in, navigation and the hash router. Views live in ./views and export mount(root, ctx),
// which may return a cleanup function.
import * as api from './api.js';
import { h, button, errorPanel, errorText, toast } from './ui.js';
import * as dashboard from './views/dashboard.js';
import * as keys from './views/keys.js';
import * as namespaces from './views/namespaces.js';
import * as pool from './views/pool.js';
import * as storage from './views/storage.js';

const ROUTES = { '': dashboard, keys, namespaces, pool, storage };

const view = document.getElementById('view');
const topbar = document.getElementById('topbar');
let cleanup = null;
let seq = 0;

function renderLogin() {
  topbar.hidden = true;
  const error = h('div', { class: 'form-error', hidden: true, role: 'alert' });
  const input = h('input', { id: 'token', type: 'password', autocomplete: 'off', placeholder: 'Master token', required: true });
  const submit = button('Sign in', { kind: 'primary', type: 'submit' });
  const form = h(
    'form',
    { class: 'form login', novalidate: true },
    h('h1', {}, api.config.title),
    h('p', { class: 'muted' }, 'Enter the master token of the admin API (IAM_MASTER_TOKEN of the backend). It stays in this browser tab only.'),
    h('div', { class: 'field' }, h('label', { for: 'token' }, 'Master token'), input),
    error,
    h('div', { class: 'actions' }, submit)
  );
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    const token = input.value.trim();
    if (!token) return;
    error.hidden = true;
    submit.disabled = true;
    try {
      await api.verifyToken(token);
      api.session.set(token);
      // Stay on the requested page, so a deep link or an expired session returns to where it was.
      route();
    } catch (err) {
      error.textContent = err.status === 401 ? 'The gateway rejected this token.' : 'Cannot verify the token: ' + errorText(err);
      error.hidden = false;
      submit.disabled = false;
    }
  });
  view.replaceChildren(h('div', { class: 'login-wrap' }, form));
  input.focus();
}

function markNav(name) {
  for (const a of topbar.querySelectorAll('nav a')) {
    a.classList.toggle('active', a.getAttribute('data-route') === name);
  }
}

async function route() {
  const mine = ++seq;
  if (cleanup) {
    try {
      cleanup();
    } catch {
      /* a failing cleanup must not block navigation */
    }
    cleanup = null;
  }
  if (!api.session.token) {
    renderLogin();
    return;
  }
  // "#/pool/chats" -> name "pool", sub "chats".
  const [name = '', sub = ''] = location.hash.replace(/^#\/?/, '').split('/');
  const mod = ROUTES[name];
  topbar.hidden = false;
  markNav(name);
  // Each navigation gets its own container, so a slow view that finishes late writes into a detached one.
  const container = h('div', { class: 'page' });
  view.replaceChildren(container);
  if (!mod) {
    container.append(h('div', { class: 'panel' }, 'Page not found. ', h('a', { href: '#/' }, 'Back to the dashboard')));
    return;
  }
  try {
    const c = await mod.mount(container, { sub });
    if (mine !== seq) {
      if (c) c();
      return;
    }
    cleanup = c || null;
  } catch (e) {
    if (mine === seq) container.replaceChildren(errorPanel(e));
  }
}

function signOut() {
  api.session.clear();
  location.hash = '#/';
  route();
}

async function boot() {
  await api.loadConfig();
  document.title = api.config.title;
  document.getElementById('brand').textContent = api.config.title;
  document.getElementById('logout').addEventListener('click', signOut);
  api.setUnauthorizedHandler(() => {
    if (!api.session.token) return;
    api.session.clear();
    toast('The gateway rejected the token. Sign in again.', 'error');
    route();
  });
  window.addEventListener('hashchange', route);
  await route();
}

boot();
