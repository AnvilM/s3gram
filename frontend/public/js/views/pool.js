// Pool registry of tgpool: bots, chats, links, probe and the selection plan.
import * as api from '../api.js';
import { h, badge, button, confirmDialog, details, errorPanel, errorText, fmtDate, formModal, healthBadge, infoDialog, attempt, parseLines, table, toast } from '../ui.js';

const TABS = ['bots', 'chats', 'links', 'tools'];
const TITLES = { bots: 'Bots', chats: 'Chats', links: 'Links', tools: 'Probe and plan' };
const ENTITY_STATES = ['active', 'disabled', 'draining'];
const LINK_STATES = ['active', 'disabled'];

// Kept while the person moves between tabs and views.
let showDeleted = false;

const botTitle = (b) => `${b.label || 'bot ' + b.id}${b.username ? ' (@' + b.username + ')' : ''}`;
const chatTitle = (c) => `${c.label || 'chat'} (${c.id}, ${c.role})`;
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
      { name: 'domain', label: 'Failure domain', hint: 'Optional. Typically the Telegram account that owns the bot.' },
    ],
    onSubmit: (v) => api.pool.createBot({ token: v.token.trim(), label: v.label.trim(), domain: v.domain.trim() }),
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
        ['Domain', b.domain],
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
      { name: 'domain', label: 'Failure domain', value: bot.domain },
      { name: 'admin_state', label: 'State', type: 'select', options: ENTITY_STATES, value: bot.admin_state },
      { name: 'token', label: 'Replace token', type: 'password', hint: 'Leave empty to keep the current token. The new token must belong to the same bot.' },
    ],
    onSubmit: async (v) => {
      const body = {};
      if (v.label.trim() !== bot.label) body.label = v.label.trim();
      if (v.domain.trim() !== bot.domain) body.domain = v.domain.trim();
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
        { title: 'Domain', render: (b) => b.domain || '—' },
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

async function createChat(data, reload) {
  const roles = [...new Set(data.chats.map((c) => c.role))];
  const chat = await formModal({
    title: 'Register chat',
    submitLabel: 'Register',
    fields: [
      { name: 'id', label: 'Telegram chat ID', required: true, placeholder: '-1001234567890' },
      {
        name: 'role',
        label: 'Role (pool)',
        required: true,
        value: roles.includes('data') || !roles.length ? 'data' : roles[0],
        hint: `Lower-case name of the pool, for example data or mirror${roles.length ? '. In use: ' + roles.join(', ') : ''}. control is reserved for recovery snapshots. The role never changes.`,
      },
      { name: 'label', label: 'Label', hint: 'Optional, at most 64 characters.' },
      { name: 'domain', label: 'Failure domain', hint: 'Optional. Typically the Telegram account that owns the chat.' },
    ],
    onSubmit: (v) => {
      const id = Number(v.id.trim());
      if (!/^-?\d+$/.test(v.id.trim()) || !Number.isSafeInteger(id)) throw new Error('Chat ID must be an integer');
      return api.pool.createChat({ id, role: v.role.trim(), label: v.label.trim(), domain: v.domain.trim() });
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
        ['Role', c.role],
        ['Domain', c.domain],
        ['State', c.deleted_at ? 'deleted' : c.admin_state],
        ['Health', healthBadge(c.health, c.health_reason)],
        ['Health since', fmtDate(c.health_since)],
        ['Created', fmtDate(c.created_at)],
        ['Updated', fmtDate(c.updated_at)],
        ['Deleted', fmtDate(c.deleted_at)],
      ]),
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
      { name: 'domain', label: 'Failure domain', value: chat.domain },
      { name: 'admin_state', label: 'State', type: 'select', options: ENTITY_STATES, value: chat.admin_state },
    ],
    onSubmit: async (v) => {
      const body = {};
      if (v.label.trim() !== chat.label) body.label = v.label.trim();
      if (v.domain.trim() !== chat.domain) body.domain = v.domain.trim();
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

async function deleteChat(chat, reload) {
  const ok = await confirmDialog({
    title: 'Delete chat',
    message: `Delete ${chatTitle(chat)}? Its links are removed and its id can never be registered again. Only a disabled or draining chat can be deleted.`,
    confirmLabel: 'Delete',
    danger: true,
  });
  if (ok) await run(() => api.pool.deleteChat(chat.id), 'Chat deleted', reload);
}

function chatsTab(data, reload) {
  return h(
    'div',
    {},
    h('div', { class: 'toolbar end' }, button('Register chat', { kind: 'primary', onClick: () => createChat(data, reload) })),
    table(
      [
        { title: 'ID', render: (c) => h('code', {}, c.id) },
        { title: 'Role', render: (c) => c.role },
        { title: 'Label', render: (c) => c.label || '—' },
        { title: 'Domain', render: (c) => c.domain || '—' },
        { title: 'State', render: stateCell },
        { title: 'Health', render: (c) => healthBadge(c.health, c.health_reason) },
        { title: 'Since', render: (c) => fmtDate(c.health_since) },
        {
          title: '',
          class: 'actions-col',
          render: (c) =>
            rowActions(
              button('Details', { small: true, onClick: () => showChat(c.id) }),
              !c.deleted_at && button('Edit', { small: true, onClick: () => editChat(c, reload) }),
              !c.deleted_at && button('Delete', { small: true, kind: 'danger', onClick: () => deleteChat(c, reload) })
            ),
        },
      ],
      data.chats,
      'No chats registered.'
    )
  );
}

// ---- links ----

/** The duties a link to a chat of the role may carry. */
const dutiesFor = (role) => (role === 'control' ? ['control'] : ['ingest', 'replicate']);

async function saveLink(data, reload, link) {
  const bots = data.bots.filter((b) => !b.deleted_at);
  const chats = data.chats.filter((c) => !c.deleted_at);
  if (!link && (!bots.length || !chats.length)) {
    toast('Register at least one bot and one chat first', 'error');
    return;
  }
  const chatById = (id) => chats.find((c) => String(c.id) === String(id));
  const role = (v) => (chatById(v.chat_id) || { role: 'data' }).role;

  const res = await formModal({
    title: link ? `Edit link ${link.bot_id} → ${link.chat_id}` : 'Create link',
    submitLabel: 'Save',
    intro: 'A link lets one bot act in one chat. Saving probes the link at once.',
    fields: [
      link
        ? { name: 'bot_label', label: 'Bot', value: String(link.bot_id), disabled: true }
        : { name: 'bot_id', label: 'Bot', type: 'select', options: bots.map((b) => ({ value: String(b.id), label: botTitle(b) + ' — ' + b.id })) },
      link
        ? { name: 'chat_label', label: 'Chat', value: String(link.chat_id), disabled: true }
        : { name: 'chat_id', label: 'Chat', type: 'select', options: chats.map((c) => ({ value: String(c.id), label: chatTitle(c) })) },
      {
        name: 'duties',
        label: 'Duties',
        type: 'checkboxes',
        value: link ? link.duties : dutiesFor((chats[0] || {}).role),
        options: (v) => dutiesFor(link ? (data.chats.find((c) => c.id === link.chat_id) || {}).role : role(v)),
        hint: 'A control chat takes exactly control; any other chat takes ingest and/or replicate.',
      },
      { name: 'admin_state', label: 'State', type: 'select', options: LINK_STATES, value: link ? link.admin_state : 'active' },
    ],
    onSubmit: async (v) => {
      const botId = link ? link.bot_id : Number(v.bot_id);
      const chatId = link ? link.chat_id : Number(v.chat_id);
      return api.pool.putLink(botId, chatId, { duties: v.duties, admin_state: v.admin_state });
    },
  });
  if (res) {
    toast('Link saved', 'ok');
    await reload();
  }
}

async function deleteLink(link, reload) {
  const ok = await confirmDialog({
    title: 'Delete link',
    message: `Remove the right of bot ${link.bot_id} to act in chat ${link.chat_id}? Files already uploaded through it stay readable.`,
    confirmLabel: 'Delete',
    danger: true,
  });
  if (ok) await run(() => api.pool.deleteLink(link.bot_id, link.chat_id), 'Link deleted', reload);
}

function linksTab(data, reload) {
  const bot = (id) => data.bots.find((b) => b.id === id);
  const chat = (id) => data.chats.find((c) => c.id === id);
  return h(
    'div',
    {},
    h('div', { class: 'toolbar end' }, button('Create link', { kind: 'primary', onClick: () => saveLink(data, reload, null) })),
    table(
      [
        { title: 'Bot', render: (l) => (bot(l.bot_id) ? [botTitle(bot(l.bot_id)), ' ', h('code', {}, l.bot_id)] : h('code', {}, l.bot_id)) },
        { title: 'Chat', render: (l) => (chat(l.chat_id) ? [chatTitle(chat(l.chat_id)), ' ', h('code', {}, l.chat_id)] : h('code', {}, l.chat_id)) },
        { title: 'Duties', render: (l) => l.duties.join(', ') },
        { title: 'State', render: (l) => badge(l.admin_state) },
        { title: 'Health', render: (l) => healthBadge(l.health, l.health_reason) },
        { title: 'Post / delete / pin', render: (l) => [yes(l.can_post), yes(l.can_delete), yes(l.can_pin)].join(' / ') },
        { title: 'Checked', render: (l) => fmtDate(l.checked_at) },
        {
          title: '',
          class: 'actions-col',
          render: (l) =>
            rowActions(button('Edit', { small: true, onClick: () => saveLink(data, reload, l) }), button('Delete', { small: true, kind: 'danger', onClick: () => deleteLink(l, reload) })),
        },
      ],
      data.links,
      'No links. A bot sends only into the chats it is linked to.'
    )
  );
}

// ---- probe and plan ----

function toolsTab(data, reload) {
  const roles = [...new Set(data.chats.map((c) => c.role))];
  const result = h('div', { class: 'plan-result' });

  const probeBtn = button('Run probe round now', {
    onClick: async () => {
      probeBtn.disabled = true;
      await run(() => api.pool.probe(), 'Probe round finished', reload);
      probeBtn.disabled = false;
    },
  });

  const purpose = h('select', { id: 'plan-purpose' }, ['ingest', 'replicate', 'control'].map((p) => h('option', { value: p }, p)));
  const poolName = h('input', { id: 'plan-pool', type: 'text', value: roles.includes('data') || !roles.length ? 'data' : roles[0], list: 'plan-roles' });
  const avoid = h('textarea', { id: 'plan-avoid', rows: 3, placeholder: '123456:-1001234567890' });
  purpose.addEventListener('change', () => {
    if (purpose.value === 'control') poolName.value = 'control';
    else if (poolName.value === 'control') poolName.value = roles.find((r) => r !== 'control') || 'data';
  });

  const planBtn = button('Show plan', { kind: 'primary', type: 'submit' });
  const form = h(
    'form',
    { class: 'form inline-form', novalidate: true },
    h('div', { class: 'field' }, h('label', { for: 'plan-purpose' }, 'Purpose'), purpose),
    h('div', { class: 'field' }, h('label', { for: 'plan-pool' }, 'Pool (chat role)'), poolName, h('datalist', { id: 'plan-roles' }, roles.map((r) => h('option', { value: r })))),
    h('div', { class: 'field' }, h('label', { for: 'plan-avoid' }, 'Avoid pairs'), avoid, h('small', { class: 'hint' }, 'One <bot id>:<chat id> per line. Optional.')),
    h('div', { class: 'actions' }, planBtn)
  );
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    planBtn.disabled = true;
    try {
      const t = await api.pool.plan({ purpose: purpose.value, pool: poolName.value.trim(), avoid: parseLines(avoid.value) });
      result.replaceChildren(
        h('div', { class: 'panel' }, h('strong', {}, 'A send would go through'), details([['Bot', h('code', {}, t.bot_id)], ['Chat', h('code', {}, t.chat_id)], ['Tier', t.tier + ' (a higher tier means more of the avoid list was relaxed)']]))
      );
    } catch (err) {
      result.replaceChildren(errorPanel(err));
    }
    planBtn.disabled = false;
  });

  return h(
    'div',
    { class: 'two-col' },
    h('section', { class: 'card' }, h('h2', {}, 'Probe'), h('p', { class: 'muted' }, 'Asks Telegram about every bot and link now and stores what it learns, instead of waiting for the next scheduled round.'), probeBtn),
    h('section', { class: 'card' }, h('h2', {}, 'Selection plan'), h('p', { class: 'muted' }, 'Shows which bot and chat a send would choose right now. It reserves nothing.'), form, result)
  );
}

const RENDER = { bots: botsTab, chats: chatsTab, links: linksTab, tools: toolsTab };

export async function mount(root, ctx) {
  const tab = TABS.includes(ctx.sub) ? ctx.sub : 'bots';
  let data = null;
  const warnings = h('div');
  const body = h('div');

  function paint() {
    warnings.replaceChildren(
      data.warnings.length ? h('div', { class: 'panel panel-warn' }, h('strong', {}, 'Warnings'), h('ul', { class: 'warnings' }, data.warnings.map((w) => h('li', {}, w)))) : null
    );
    body.replaceChildren(RENDER[tab](data, reload));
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
    h('p', { class: 'muted' }, 'The Telegram bots and chats that data is stored through, and the links between them.'),
    warnings,
    h('nav', { class: 'tabs' }, TABS.map((t) => h('a', { class: 'tab' + (t === tab ? ' active' : ''), href: '#/pool/' + t }, TITLES[t]))),
    body
  );
  await reload();
}
