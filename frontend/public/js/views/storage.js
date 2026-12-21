// Storage: where the stored files are (per bot and chat and per namespace), and how much repair is waiting.
import * as api from '../api.js';
import { h, button, errorPanel, fmtBytes, fmtNumber, table } from '../ui.js';

function stat(label, value, kind) {
  return h('div', { class: 'stat' }, h('div', { class: 'stat-value' + (kind ? ' ' + kind : '') }, value), h('div', { class: 'stat-label' }, label));
}

export async function mount(root) {
  const body = h('div');

  async function load() {
    try {
      // The registry only adds names to the ids; the page works without it.
      const [usage, overview] = await Promise.all([api.storage.usage(), api.pool.overview().catch(() => null)]);
      const bots = new Map(((overview && overview.bots) || []).map((b) => [b.id, b]));
      const chats = new Map(((overview && overview.chats) || []).map((c) => [c.id, c]));
      const botName = (id) => {
        const b = bots.get(id);
        return [b && (b.label || (b.username && '@' + b.username)), ' ', h('code', {}, id)];
      };
      const chatName = (id) => {
        const c = chats.get(id);
        return [c && c.label, ' ', h('code', {}, id), c && ' (' + c.type + ')'];
      };

      const files = usage.files.reduce((n, f) => n + f.files, 0);
      const bytes = usage.files.reduce((n, f) => n + f.bytes, 0);
      body.replaceChildren(
        h(
          'div',
          { class: 'stats stats-wide' },
          stat('stored files (ok)', fmtNumber(files)),
          stat('size', fmtBytes(bytes)),
          stat('bad files', fmtNumber(usage.bad_files), usage.bad_files ? 'bad' : ''),
          stat('groups awaiting repair', fmtNumber(usage.groups_pending_repair), usage.groups_pending_repair ? 'warn' : '')
        ),
        h('h2', {}, 'By bot and chat'),
        table(
          [
            { title: 'Bot', render: (f) => botName(f.bot_id) },
            { title: 'Chat', render: (f) => chatName(f.chat_id) },
            { title: 'Files', class: 'num', render: (f) => fmtNumber(f.files) },
            { title: 'Size', class: 'num', render: (f) => fmtBytes(f.bytes) },
            { title: 'Pending groups', class: 'num', render: (f) => fmtNumber(f.pending_groups) },
          ],
          usage.files,
          'No stored files yet.'
        ),
        h('h2', {}, 'By namespace'),
        table(
          [
            { title: 'Namespace', render: (n) => (n.bucket === null ? 'default' : n.bucket) },
            { title: 'File groups', class: 'num', render: (n) => fmtNumber(n.groups) },
            { title: 'Missing a copy', class: 'num', render: (n) => fmtNumber(n.groups_missing_copy) },
            { title: 'Hidden', class: 'num', render: (n) => fmtNumber(n.hidden_groups) },
          ],
          usage.namespaces,
          'No file groups yet.'
        ),
        h('p', { class: 'muted' }, 'Counts cover stored files in the ok state. A size is the sum of the sizes of the file groups of the counted files. Pending groups are the groups of a row that miss a required copy. A hidden group has no file in a chat of the namespace of its bucket.')
      );
    } catch (e) {
      body.replaceChildren(errorPanel(e));
    }
  }

  root.append(h('div', { class: 'page-head' }, h('h1', {}, 'Storage'), h('div', { class: 'toolbar' }, button('Refresh', { onClick: load }))), body);
  await load();
}
