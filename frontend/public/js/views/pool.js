// Pool registry of tgpool: bots, and chats with their bots, sources and links.
import * as api from '../api.js';
import { h, badge, button, confirmDialog, details, errorPanel, errorText, fmtDate, formModal, healthBadge, infoDialog, attempt, table, toast } from '../ui.js';

const TABS = ['bots', 'chats'];
const TITLES = { bots: 'Bots', chats: 'Chats' };
const ENTITY_STATES = ['active', 'disabled', 'draining'];
const CHAT_TYPES = ['storage', 'forward'];

// Kept while the person moves between tabs and views.
let showDeleted = false;

const botTitle = (b) => `${b.label || 'bot ' + b.id}${b.username ? ' (@' + b.username + ')' : ''}`;
const chatTitle = (c) => `${c.label || 'chat'} (${c.id}, ${c.type})`;
const yes = (v) => (v ? 'yes' : 'no');

function stateCell(e) {
  return e.deleted_at ? badge('deleted') : badge(e.admin_state);
}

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
        ['State', b.deleted_at ? 'deleted' : b.admin_state],
        ['Health', healthBadge(b.health, b.health_reason)],
        ['Health since', fmtDate(b.health_since)],
        ['Created', fmtDate(b.created_at)],
        ['Updated', fmtDate(b.updated_at)],
        ['Deleted', fmtDate(b.deleted_at)],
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
      { name: 'admin_state', label: 'State', type: 'select', options: ENTITY_STATES, value: bot.admin_state },
      { name: 'token', label: 'Replace token', type: 'password', hint: 'Leave empty to keep the current token. The new token must belong to the same bot.' },
    ],
    onSubmit: async (v) => {
      const body = {};
      if (v.label.trim() !== bot.label) body.label = v.label.trim();
      if (v.admin_state !== bot.admin_state) body.admin_state = v.admin_state;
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
    message: `Delete ${botTitle(bot)}? Its token is wiped, its links are removed and its id can never be registered again. Only a disabled or draining bot can be deleted.`,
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
        { title: 'State', render: stateCell },
        { title: 'Health', render: (b) => healthBadge(b.health, b.health_reason) },
        { title: 'Since', render: (b) => fmtDate(b.health_since) },
        {
          title: '',
          class: 'actions-col',
          render: (b) =>
            rowActions(
              button('Details', { small: true, onClick: () => showBot(b.id) }),
              !b.deleted_at && button('Edit', { small: true, onClick: () => editBot(b, reload) }),
              !b.deleted_at && button('Delete', { small: true, kind: 'danger', onClick: () => deleteBot(b, reload) })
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
        value: 'storage',
        hint: 'A storage chat receives new files; a forward chat holds copies of the files of its source chats. The type never changes.',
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

/** The details of a chat with the links of its bots; a check reloads the page data and repaints the list. */
async function showChat(id, getData, reload) {
  try {
    const c = await api.pool.getChat(id);
    const links = h('div');
    const check = async (botId) => {
      try {
        const res = await api.pool.checkChatBot(c.id, botId);
        toast(res.checked ? 'Link checked' : 'Telegram could not be asked', res.checked ? 'ok' : 'error');
        await reload();
        paint();
      } catch (e) {
        toast(errorText(e), 'error');
      }
    };
    const paint = () => {
      const data = getData();
      const bot = (botId) => data.bots.find((b) => b.id === botId);
      links.replaceChildren(
        table(
          [
            { title: 'Bot', render: (l) => (bot(l.bot_id) ? [botTitle(bot(l.bot_id)), ' ', h('code', {}, l.bot_id)] : h('code', {}, l.bot_id)) },
            { title: 'Health', render: (l) => healthBadge(l.health, l.health_reason) },
            { title: 'Post / delete', render: (l) => [yes(l.can_post), yes(l.can_delete)].join(' / ') },
            { title: 'Checked', render: (l) => fmtDate(l.checked_at) },
            { title: '', class: 'actions-col', render: (l) => button('Check', { small: true, onClick: () => check(l.bot_id) }) },
          ],
          data.links.filter((l) => l.chat_id === c.id),
          'No links.'
        )
      );
    };
    paint();
    infoDialog({
      title: 'Chat ' + c.id,
      wide: true,
      content: h(
        'div',
        {},
        details([
          ['Label', c.label],
          ['Type', c.type],
          ['State', c.deleted_at ? 'deleted' : c.admin_state],
          ['Health', healthBadge(c.health, c.health_reason)],
          ['Health since', fmtDate(c.health_since)],
          ['Created', fmtDate(c.created_at)],
          ['Updated', fmtDate(c.updated_at)],
          ['Deleted', fmtDate(c.deleted_at)],
        ]),
        h('h2', {}, 'Links'),
        links
      ),
    });
  } catch (e) {
    toast(errorText(e), 'error');
  }
}

async function editChat(chat, reload) {
  const res = await formModal({
    title: 'Edit chat ' + chat.id,
    fields: [
      { name: 'label', label: 'Label', value: chat.label },
      { name: 'admin_state', label: 'State', type: 'select', options: ENTITY_STATES, value: chat.admin_state },
    ],
    onSubmit: async (v) => {
      const body = {};
      if (v.label.trim() !== chat.label) body.label = v.label.trim();
      if (v.admin_state !== chat.admin_state) body.admin_state = v.admin_state;
      if (!Object.keys(body).length) return 'unchanged';
      await api.pool.patchChat(chat.id, body);
      return 'saved';
    },
  });
  if (res === 'saved') {
    toast('Chat updated', 'ok');
    await reload();
  } else if (res === 'unchanged') toast('Nothing to change');
}

/** A dialog with checkboxes that replaces one list of a chat. */
async function setList({ title, intro, label, options, selected, save, okMessage, reload }) {
  const res = await formModal({
    title,
    intro,
    fields: [{ name: 'ids', label, type: 'checkboxes', value: selected.map(String), options }],
    onSubmit: (v) => save(v.ids.map(Number)),
  });
  if (!res) return;
  if (res.checked) toast(okMessage, 'ok');
  else toast(okMessage + '. Telegram could not be asked about the new links.', 'error');
  await reload();
}

function setBots(chat, data, reload) {
  const bots = data.bots.filter((b) => !b.deleted_at);
  if (!bots.length) {
    toast('Register a bot first', 'error');
    return;
  }
  return setList({
    title: 'Bots of chat ' + chat.id,
    intro: 'Every bot must be an administrator with the right to post in the chat and in its source chats.',
    label: 'Bots',
    options: bots.map((b) => ({ value: String(b.id), label: botTitle(b) + ' — ' + b.id })),
    selected: chat.bot_ids,
    save: (ids) => api.pool.setChatBots(chat.id, ids),
    okMessage: 'Bots saved',
    reload,
  });
}

function setSources(chat, data, reload) {
  const storage = data.chats.filter((c) => !c.deleted_at && c.type === 'storage');
  if (!storage.length) {
    toast('Register a storage chat first', 'error');
    return;
  }
  return setList({
    title: 'Sources of chat ' + chat.id,
    intro: 'The forward chat holds a copy of every file of its sources.',
    label: 'Storage chats',
    options: storage.map((c) => ({ value: String(c.id), label: chatTitle(c) })),
    selected: chat.source_chat_ids,
    save: (ids) => api.pool.setChatSources(chat.id, ids),
    okMessage: 'Sources saved',
    reload,
  });
}

async function deleteChat(chat, reload) {
  const ok = await confirmDialog({
    title: 'Delete chat',
    message: `Delete ${chatTitle(chat)}? Its bots, sources and links are removed and its id can never be registered again. Only a disabled or draining chat can be deleted.`,
    confirmLabel: 'Delete',
    danger: true,
  });
  if (ok) await run(() => api.pool.deleteChat(chat.id), 'Chat deleted', reload);
}

function chatsTab(data, reload, getData) {
  const botName = (id) => {
    const b = data.bots.find((x) => x.id === id);
    return b ? b.label || (b.username && '@' + b.username) || String(id) : String(id);
  };
  const chatName = (id) => {
    const c = data.chats.find((x) => x.id === id);
    return (c && c.label) || String(id);
  };
  return h(
    'div',
    {},
    h('div', { class: 'toolbar end' }, button('Register chat', { kind: 'primary', onClick: () => createChat(reload) })),
    table(
      [
        { title: 'ID', render: (c) => h('code', {}, c.id) },
        { title: 'Type', render: (c) => c.type },
        { title: 'Label', render: (c) => c.label || '—' },
        { title: 'Bots', render: (c) => c.bot_ids.map(botName).join(', ') || '—' },
        { title: 'Sources', render: (c) => c.source_chat_ids.map(chatName).join(', ') || '—' },
        { title: 'State', render: stateCell },
        { title: 'Health', render: (c) => healthBadge(c.health, c.health_reason) },
        {
          title: '',
          class: 'actions-col',
          render: (c) =>
            rowActions(
              button('Details', { small: true, onClick: () => showChat(c.id, getData, reload) }),
              !c.deleted_at && button('Edit', { small: true, onClick: () => editChat(c, reload) }),
              !c.deleted_at && button('Set bots', { small: true, onClick: () => setBots(c, data, reload) }),
              !c.deleted_at && c.type === 'forward' && button('Set sources', { small: true, onClick: () => setSources(c, data, reload) }),
              !c.deleted_at && button('Delete', { small: true, kind: 'danger', onClick: () => deleteChat(c, reload) })
            ),
        },
      ],
      data.chats,
      'No chats registered.'
    )
  );
}

const RENDER = { bots: botsTab, chats: chatsTab };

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
    body.replaceChildren(RENDER[tab](data, reload, () => data));
  }
  async function reload() {
    try {
      data = await api.pool.overview(showDeleted);
      paint();
    } catch (e) {
      body.replaceChildren(errorPanel(e));
    }
  }

  const toggle = h('input', { type: 'checkbox', checked: showDeleted });
  toggle.addEventListener('change', () => {
    showDeleted = toggle.checked;
    reload();
  });

  root.append(
    h('div', { class: 'page-head' }, h('h1', {}, 'Pool'), h('div', { class: 'toolbar' }, h('label', { class: 'check' }, toggle, ' Show deleted'), button('Refresh', { onClick: reload }))),
    h('p', { class: 'muted' }, 'The Telegram bots and chats that data is stored through.'),
    warnings,
    h('nav', { class: 'tabs' }, TABS.map((t) => h('a', { class: 'tab' + (t === tab ? ' active' : ''), href: '#/pool/' + t }, TITLES[t]))),
    body
  );
  await reload();
}
