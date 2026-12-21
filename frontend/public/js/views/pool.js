// Registry of tgpool: the bots and chats that mirror Telegram, and the links between them.
import * as api from '../api.js';
import { h, button, confirmDialog, details, errorPanel, errorText, fmtDate, formModal, healthBadge, infoDialog, attempt, table, toast } from '../ui.js';

const TABS = ['bots', 'chats', 'links'];
const TITLES = { bots: 'Bots', chats: 'Chats', links: 'Links' };
const CHAT_TYPES = ['inbox', 'storage'];

const botTitle = (b) => `${b.label || 'bot ' + b.id}${b.username ? ' (@' + b.username + ')' : ''}`;
const chatTitle = (c) => `${c.label || 'chat'} (${c.id}, ${c.type})`;
const yes = (v) => (v ? 'yes' : 'no');

function rowActions(...buttons) {
  return h('div', { class: 'row-actions' }, buttons);
}

async function run(fn, okMessage, reload) {
  if (await attempt(fn, okMessage)) await reload();
}

// ---- bots ----

async function createBot(reload) {
  const bot = await formModal({
    title: 'Register bot',
    submitLabel: 'Register',
    intro: 'The token is checked with Telegram and stored sealed. It is never shown again.',
    fields: [
      { name: 'token', label: 'Bot token', type: 'password', required: true, placeholder: '123456:ABC…' },
      { name: 'label', label: 'Label', hint: 'Optional, at most 64 characters.' },
    ],
    onSubmit: (v) => api.pool.createBot({ token: v.token.trim(), label: v.label.trim() }),
  });
  if (bot) {
    toast(`Bot ${bot.id} registered`, 'ok');
    await reload();
  }
}

async function showBot(id) {
  try {
    const b = await api.pool.getBot(id);
    infoDialog({
      title: 'Bot ' + b.id,
      content: details([
        ['Label', b.label],
        ['Username', b.username && '@' + b.username],
        ['Health', healthBadge(b.health, b.health_reason)],
        ['Health since', fmtDate(b.health_since)],
        ['Created', fmtDate(b.created_at)],
        ['Updated', fmtDate(b.updated_at)],
      ]),
    });
  } catch (e) {
    toast(errorText(e), 'error');
  }
}

async function editBot(bot, reload) {
  const res = await formModal({
    title: 'Edit bot ' + bot.id,
    fields: [
      { name: 'label', label: 'Label', value: bot.label },
      { name: 'token', label: 'Replace token', type: 'password', hint: 'Leave empty to keep the current token. The new token must belong to the same bot.' },
    ],
    onSubmit: async (v) => {
      const body = {};
      if (v.label.trim() !== bot.label) body.label = v.label.trim();
      if (v.token.trim()) body.token = v.token.trim();
      if (!Object.keys(body).length) return 'unchanged';
      await api.pool.patchBot(bot.id, body);
      return 'saved';
    },
  });
  if (res === 'saved') {
    toast('Bot updated', 'ok');
    await reload();
  } else if (res === 'unchanged') toast('Nothing to change');
}

async function deleteBot(bot, reload) {
  const ok = await confirmDialog({
    title: 'Delete bot',
    message: `Delete ${botTitle(bot)}? Its token is wiped and its links are removed. The bot leaves every namespace.`,
    confirmLabel: 'Delete',
    danger: true,
  });
  if (ok) await run(() => api.pool.deleteBot(bot.id), 'Bot deleted', reload);
}

function botsTab(data, reload) {
  return h(
    'div',
    {},
    h('div', { class: 'toolbar end' }, button('Register bot', { kind: 'primary', onClick: () => createBot(reload) })),
    table(
      [
        { title: 'ID', render: (b) => h('code', {}, b.id) },
        { title: 'Label', render: (b) => b.label || '—' },
        { title: 'Username', render: (b) => (b.username ? '@' + b.username : '—') },
        { title: 'Health', render: (b) => healthBadge(b.health, b.health_reason) },
        { title: 'Since', render: (b) => fmtDate(b.health_since) },
        {
          title: '',
          class: 'actions-col',
          render: (b) =>
            rowActions(
              button('Details', { small: true, onClick: () => showBot(b.id) }),
              button('Edit', { small: true, onClick: () => editBot(b, reload) }),
              button('Delete', { small: true, kind: 'danger', onClick: () => deleteBot(b, reload) })
            ),
        },
      ],
      data.bots,
      'No bots registered.'
    )
  );
}

// ---- chats ----

async function createChat(reload) {
  const chat = await formModal({
    title: 'Register chat',
    submitLabel: 'Register',
    fields: [
      { name: 'id', label: 'Telegram chat ID', required: true, placeholder: '-1001234567890' },
      {
        name: 'type',
        label: 'Type',
        type: 'select',
        options: CHAT_TYPES,
        value: 'inbox',
        hint: 'An inbox chat receives uploads. A storage chat receives forwarded copies. The type never changes.',
      },
      { name: 'label', label: 'Label', hint: 'Optional, at most 64 characters.' },
    ],
    onSubmit: (v) => {
      const id = Number(v.id.trim());
      if (!/^-?\d+$/.test(v.id.trim()) || !Number.isSafeInteger(id)) throw new Error('Chat ID must be an integer');
      return api.pool.createChat({ id, type: v.type, label: v.label.trim() });
    },
  });
  if (chat) {
    toast(`Chat ${chat.id} registered`, 'ok');
    await reload();
  }
}

async function showChat(id) {
  try {
    const c = await api.pool.getChat(id);
    infoDialog({
      title: 'Chat ' + c.id,
      content: details([
        ['Label', c.label],
        ['Type', c.type],
        ['Health', healthBadge(c.health, c.health_reason)],
        ['Health since', fmtDate(c.health_since)],
        ['Created', fmtDate(c.created_at)],
        ['Updated', fmtDate(c.updated_at)],
      ]),
    });
  } catch (e) {
    toast(errorText(e), 'error');
  }
}

async function editChat(chat, reload) {
  const res = await formModal({
    title: 'Edit chat ' + chat.id,
    fields: [{ name: 'label', label: 'Label', value: chat.label }],
    onSubmit: async (v) => {
      if (v.label.trim() === chat.label) return 'unchanged';
      await api.pool.patchChat(chat.id, { label: v.label.trim() });
      return 'saved';
    },
  });
  if (res === 'saved') {
    toast('Chat updated', 'ok');
    await reload();
  } else if (res === 'unchanged') toast('Nothing to change');
}

async function deleteChat(chat, reload) {
  const ok = await confirmDialog({
    title: 'Delete chat',
    message: `Delete ${chatTitle(chat)}? Its links are removed and the chat leaves every namespace. Files stored in it are kept and become usable again when the chat is registered again.`,
    confirmLabel: 'Delete',
    danger: true,
  });
  if (ok) await run(() => api.pool.deleteChat(chat.id), 'Chat deleted', reload);
}

function chatsTab(data, reload) {
  return h(
    'div',
    {},
    h('div', { class: 'toolbar end' }, button('Register chat', { kind: 'primary', onClick: () => createChat(reload) })),
    table(
      [
        { title: 'ID', render: (c) => h('code', {}, c.id) },
        { title: 'Type', render: (c) => c.type },
        { title: 'Label', render: (c) => c.label || '—' },
        { title: 'Health', render: (c) => healthBadge(c.health, c.health_reason) },
        { title: 'Since', render: (c) => fmtDate(c.health_since) },
        {
          title: '',
          class: 'actions-col',
          render: (c) =>
            rowActions(
              button('Details', { small: true, onClick: () => showChat(c.id) }),
              button('Edit', { small: true, onClick: () => editChat(c, reload) }),
              button('Delete', { small: true, kind: 'danger', onClick: () => deleteChat(c, reload) })
            ),
        },
      ],
      data.chats,
      'No chats registered.'
    )
  );
}

// ---- links ----

async function checkLink(link, reload) {
  try {
    const res = await api.pool.checkLink(link.chat_id, link.bot_id);
    toast(res.checked ? 'Link checked' : 'Telegram could not be asked', res.checked ? 'ok' : 'error');
    await reload();
  } catch (e) {
    toast(errorText(e), 'error');
  }
}

function linksTab(data, reload) {
  const bot = (id) => data.bots.find((b) => b.id === id);
  const chat = (id) => data.chats.find((c) => c.id === id);
  return h(
    'div',
    {},
    h('p', { class: 'muted' }, 'Every bot has a link to every chat. A bot needs the right to post in a chat to send into it, and the right to delete to remove its messages.'),
    table(
      [
        { title: 'Bot', render: (l) => (bot(l.bot_id) ? [botTitle(bot(l.bot_id)), ' ', h('code', {}, l.bot_id)] : h('code', {}, l.bot_id)) },
        { title: 'Chat', render: (l) => (chat(l.chat_id) ? [chatTitle(chat(l.chat_id))] : h('code', {}, l.chat_id)) },
        { title: 'Health', render: (l) => healthBadge(l.health, l.health_reason) },
        { title: 'Post / delete', render: (l) => [yes(l.can_post), yes(l.can_delete)].join(' / ') },
        { title: 'Checked', render: (l) => fmtDate(l.checked_at) },
        { title: '', class: 'actions-col', render: (l) => button('Check', { small: true, onClick: () => checkLink(l, reload) }) },
      ],
      data.links,
      'No links.'
    )
  );
}

const RENDER = { bots: botsTab, chats: chatsTab, links: linksTab };

export async function mount(root, ctx) {
  const tab = TABS.includes(ctx.sub) ? ctx.sub : 'bots';
  let data = null;
  const warnings = h('div');
  const body = h('div');

  function paint() {
    warnings.replaceChildren(
      data.warnings.length ? h('div', { class: 'panel panel-warn' }, h('strong', {}, 'Warnings'), h('ul', { class: 'warnings' }, data.warnings.map((w) => h('li', {}, w)))) : null,
      h('p', { class: 'muted' }, 'Failed deletions: ' + data.failed_deletes)
    );
    body.replaceChildren(RENDER[tab](data, reload));
  }
  async function reload() {
    try {
      data = await api.pool.overview();
      paint();
    } catch (e) {
      body.replaceChildren(errorPanel(e));
    }
  }

  root.append(
    h('div', { class: 'page-head' }, h('h1', {}, 'Pool'), h('div', { class: 'toolbar' }, button('Refresh', { onClick: reload }))),
    h('p', { class: 'muted' }, 'The Telegram bots and chats that data is stored through. Which of them hold which data is set in the namespaces.'),
    warnings,
    h('nav', { class: 'tabs' }, TABS.map((t) => h('a', { class: 'tab' + (t === tab ? ' active' : ''), href: '#/pool/' + t }, TITLES[t]))),
    body
  );
  await reload();
}
