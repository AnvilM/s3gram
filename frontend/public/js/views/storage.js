// Storage: where the stored files are (per bot, chat and pool), and how much repair is waiting.
import * as api from '../api.js';
import { h, badge, button, errorPanel, fmtBytes, fmtNumber, table } from '../ui.js';

function stat(label, value, kind) {
  return h('div', { class: 'stat' }, h('div', { class: 'stat-value' + (kind ? ' ' + kind : '') }, value), h('div', { class: 'stat-label' }, label));
}

export async function mount(root) {
  const body = h('div');

  async function load() {
    try {
      // The registry only adds names to the ids; the page works without it.
      const [usage, overview] = await Promise.all([api.storage.usage(), api.pool.overview(true).catch(() => null)]);
      const bots = new Map(((overview && overview.bots) || []).map((b) => [b.id, b]));
      const chats = new Map(((overview && overview.chats) || []).map((c) => [c.id, c]));
      const botName = (id) => {
        const b = bots.get(id);
        return [b && (b.label || (b.username && '@' + b.username)), ' ', h('code', {}, id)];
      };
      const chatName = (id) => {
        const c = chats.get(id);
        return [c && c.label, ' ', h('code', {}, id)];
      };

      const files = usage.files.reduce((n, f) => n + f.files, 0);
      const bytes = usage.files.reduce((n, f) => n + f.bytes, 0);
      const perPool = new Map();
      for (const f of usage.files) {
        const p = perPool.get(f.pool) || { pool: f.pool, files: 0, bytes: 0 };
        p.files += f.files;
        p.bytes += f.bytes;
        perPool.set(f.pool, p);
      }

      body.replaceChildren(
        h(
          'div',
          { class: 'stats stats-wide' },
          stat('stored files (ok)', fmtNumber(files)),
          stat('size', fmtBytes(bytes)),
          stat('bad files', fmtNumber(usage.bad_files), usage.bad_files ? 'bad' : ''),
          stat('groups awaiting repair', fmtNumber(usage.groups_pending_repair), usage.groups_pending_repair ? 'warn' : '')
        ),
        h('h2', {}, 'By pool'),
        table(
          [
            { title: 'Pool', render: (p) => badge(p.pool, 'neutral') },
            { title: 'Files', class: 'num', render: (p) => fmtNumber(p.files) },
            { title: 'Size', class: 'num', render: (p) => fmtBytes(p.bytes) },
          ],
          [...perPool.values()],
          'No stored files yet.'
        ),
        h('h2', {}, 'By bot and chat'),
        table(
          [
            { title: 'Bot', render: (f) => botName(f.bot_id) },
            { title: 'Chat', render: (f) => chatName(f.chat_id) },
            { title: 'Pool', render: (f) => f.pool },
            { title: 'Files', class: 'num', render: (f) => fmtNumber(f.files) },
            { title: 'Size', class: 'num', render: (f) => fmtBytes(f.bytes) },
          ],
          usage.files,
          'No stored files yet.'
        ),
        h('p', { class: 'muted' }, 'Counts cover stored files in the ok state. A size is the sum of the sizes of the file groups of the counted files.')
      );
    } catch (e) {
      body.replaceChildren(errorPanel(e));
    }
  }

  root.append(h('div', { class: 'page-head' }, h('h1', {}, 'Storage'), h('div', { class: 'toolbar' }, button('Refresh', { onClick: load }))), body);
  await load();
}
