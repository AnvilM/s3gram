// Recovery: the state of the snapshot scheduler, the list of snapshots and a manual snapshot.
import * as api from '../api.js';
import { h, badge, button, errorPanel, fmtDate, fmtDuration, attempt, table, toast, truncate } from '../ui.js';

const LIMITS = [10, 25, 50, 100, 200];

function databasesCell(s) {
  if (!Array.isArray(s.databases) || !s.databases.length) return '—';
  return h('span', { class: 'dbs' }, s.databases.map((d) => h('span', { class: 'tag', title: 'schema version ' + d.schema_version }, `${d.name} v${d.schema_version}`)));
}

function statusPanel(st) {
  return h(
    'dl',
    { class: 'kv' },
    h('dt', {}, 'Running'),
    h('dd', {}, st.running ? [badge('running'), ' started ' + fmtDate(st.running.started_at) + ' (' + st.running.trigger + ')'] : 'no snapshot is running'),
    h('dt', {}, 'Last success'),
    h('dd', {}, st.last_success ? fmtDate(st.last_success.started_at) + ' (' + st.last_success.trigger + ')' : 'never'),
    h('dt', {}, 'Next scheduled run'),
    h('dd', {}, fmtDate(st.next_run_at))
  );
}

export async function mount(root) {
  let limit = 25;
  let timer = null;
  let stopped = false;
  const statusBox = h('section', { class: 'card' });
  const listBox = h('div');
  const startBtn = button('Take snapshot now', { kind: 'primary' });
  const limitSel = h('select', { id: 'limit' }, LIMITS.map((n) => h('option', { value: n, selected: n === limit }, String(n))));
  limitSel.addEventListener('change', () => {
    limit = Number(limitSel.value);
    load();
  });

  async function load() {
    clearTimeout(timer);
    let running = false;
    try {
      const [st, list] = await Promise.all([api.recovery.status(), api.recovery.list(limit)]);
      running = Boolean(st.running);
      startBtn.disabled = running;
      statusBox.replaceChildren(h('h2', {}, 'Status'), statusPanel(st));
      listBox.replaceChildren(
        table(
          [
            { title: 'ID', render: (s) => h('code', { title: s.id }, s.id.slice(0, 8)) },
            { title: 'Status', render: (s) => badge(s.status) },
            { title: 'Trigger', render: (s) => s.trigger },
            { title: 'Started', render: (s) => fmtDate(s.started_at) },
            { title: 'Duration', render: (s) => fmtDuration(s.started_at, s.finished_at) },
            { title: 'Databases', render: databasesCell },
            { title: 'Purged', render: (s) => (s.purged ? 'yes' : 'no') },
            { title: 'Error', render: (s) => (s.error ? h('span', { class: 'err-text', title: s.error }, truncate(s.error, 90)) : '—') },
          ],
          list.snapshots,
          'No snapshots yet.'
        )
      );
    } catch (e) {
      statusBox.replaceChildren(errorPanel(e));
    }
    // While a snapshot runs, look again soon; otherwise follow the configured refresh, if any.
    if (stopped) return;
    const next = running ? 3000 : api.config.pollSeconds > 0 ? api.config.pollSeconds * 1000 : 0;
    if (next) timer = setTimeout(() => root.isConnected && load(), next);
  }

  startBtn.addEventListener('click', async () => {
    startBtn.disabled = true;
    let id = null;
    const ok = await attempt(async () => {
      id = (await api.recovery.start()).id;
    });
    if (ok) toast('Snapshot started: ' + id.slice(0, 8), 'ok');
    await load();
  });

  root.append(
    h('div', { class: 'page-head' }, h('h1', {}, 'Recovery'), h('div', { class: 'toolbar' }, button('Refresh', { onClick: load }), startBtn)),
    h('p', { class: 'muted' }, 'Snapshots of the databases and the pool registry, kept in the control chats of Telegram. Only one snapshot runs at a time.'),
    statusBox,
    h('div', { class: 'page-head sub' }, h('h2', {}, 'Snapshots'), h('div', { class: 'toolbar' }, h('label', { for: 'limit' }, 'Show'), limitSel)),
    listBox
  );
  await load();
  return () => {
    stopped = true;
    clearTimeout(timer);
  };
}
