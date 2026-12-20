// Dashboard: one card per backend area, each loaded on its own so one failing service does not hide the rest.
import * as api from '../api.js';
import { h, badge, button, errorText, fmtBytes, fmtDate, fmtNumber } from '../ui.js';

function card(title, href, settled, render) {
  const body = settled.status === 'rejected' ? h('p', { class: 'card-error' }, errorText(settled.reason)) : render(settled.value);
  return h('section', { class: 'card' }, h('h2', {}, h('a', { href }, title)), body);
}

function stat(label, value, kind) {
  return h('div', { class: 'stat' }, h('div', { class: 'stat-value' + (kind ? ' ' + kind : '') }, value), h('div', { class: 'stat-label' }, label));
}

function poolCard(s) {
  return card('Pool', '#/pool', s, (o) => {
    const dead = (list) => list.filter((x) => x.health === 'dead').length;
    return h(
      'div',
      {},
      h(
        'div',
        { class: 'stats' },
        stat('bots', o.bots.length),
        stat('dead bots', dead(o.bots), dead(o.bots) ? 'bad' : ''),
        stat('chats', o.chats.length),
        stat('dead chats', dead(o.chats), dead(o.chats) ? 'bad' : ''),
        stat('links', o.links.length),
        stat('dead links', dead(o.links), dead(o.links) ? 'bad' : '')
      ),
      o.warnings.length ? h('ul', { class: 'warnings' }, o.warnings.map((w) => h('li', {}, w))) : h('p', { class: 'muted' }, 'No warnings.')
    );
  });
}

function recoveryCard(s) {
  return card('Recovery', '#/recovery', s, (st) =>
    h(
      'dl',
      { class: 'kv' },
      h('dt', {}, 'Running'),
      h('dd', {}, st.running ? [badge('running'), ' since ' + fmtDate(st.running.started_at)] : 'no'),
      h('dt', {}, 'Last success'),
      h('dd', {}, st.last_success ? fmtDate(st.last_success.started_at) : 'never'),
      h('dt', {}, 'Next run'),
      h('dd', {}, fmtDate(st.next_run_at))
    )
  );
}

function storageCard(s) {
  return card('Storage', '#/storage', s, (u) => {
    const files = u.files.reduce((n, f) => n + f.files, 0);
    const bytes = u.files.reduce((n, f) => n + f.bytes, 0);
    return h(
      'div',
      { class: 'stats' },
      stat('stored files', fmtNumber(files)),
      stat('size', fmtBytes(bytes)),
      stat('bad files', fmtNumber(u.bad_files), u.bad_files ? 'bad' : ''),
      stat('groups awaiting repair', fmtNumber(u.groups_pending_repair), u.groups_pending_repair ? 'warn' : '')
    );
  });
}

function keysCard(s) {
  return card('Access keys', '#/keys', s, (r) => {
    const active = r.items.filter((k) => k.status === 'active').length;
    return h('div', { class: 'stats' }, stat('keys', r.items.length), stat('active', active), stat('disabled', r.items.length - active));
  });
}

export async function mount(root) {
  const grid = h('div', { class: 'grid' });
  const updated = h('span', { class: 'muted' });
  async function load() {
    const [pool, rec, sto, keys] = await Promise.allSettled([api.pool.overview(false), api.recovery.status(), api.storage.usage(), api.keys.list()]);
    grid.replaceChildren(poolCard(pool), recoveryCard(rec), storageCard(sto), keysCard(keys));
    updated.textContent = 'Updated ' + new Date().toLocaleTimeString();
  }
  root.append(h('div', { class: 'page-head' }, h('h1', {}, 'Dashboard'), h('div', { class: 'toolbar' }, updated, button('Refresh', { onClick: load }))), grid);
  await load();

  let timer = null;
  if (api.config.pollSeconds > 0) {
    timer = setInterval(() => {
      if (root.isConnected) load();
    }, api.config.pollSeconds * 1000);
  }
  return () => clearInterval(timer);
}
