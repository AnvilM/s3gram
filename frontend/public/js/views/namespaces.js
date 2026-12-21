// Namespaces of blobstore: which bots upload and forward, and which chats hold the data of a bucket.
import * as api from '../api.js';
import { h, button, confirmDialog, errorPanel, fmtDate, fmtNumber, formModal, attempt, toast } from '../ui.js';

const BUCKET_NAME = /^[a-z0-9.-]{3,63}$/;

const botLabel = (b) => `${b.label || (b.username && '@' + b.username) || 'bot'} — ${b.id}`;
const chatLabel = (c) => `${c.label || 'chat'} — ${c.id}`;

/** The members of a namespace as the lists of the editor and of the card show them. */
const LISTS = [
  { key: 'upload_bot_ids', title: 'Upload bots', kind: 'bot' },
  { key: 'inbox_chat_ids', title: 'Inbox chats', kind: 'inbox' },
  { key: 'copy_bot_ids', title: 'Copy bots', kind: 'bot' },
  { key: 'storage_chat_ids', title: 'Storage chats', kind: 'storage' },
];

function optionsOf(list, pool) {
  if (list.kind === 'bot') return pool.bots.map((b) => ({ value: String(b.id), label: botLabel(b) }));
  return pool.chats.filter((c) => c.type === list.kind).map((c) => ({ value: String(c.id), label: chatLabel(c) }));
}

function namesOf(list, ids, pool) {
  if (!ids.length) return '—';
  const known = list.kind === 'bot' ? pool.bots : pool.chats;
  return ids
    .map((id) => {
      const e = known.find((x) => x.id === id);
      return e ? (list.kind === 'bot' ? botLabel(e) : chatLabel(e)) : String(id);
    })
    .join(', ');
}

/** The dialog that creates a bucket namespace (ns is null) or replaces the members of one. */
async function editNamespace(ns, bucket, pool, reload) {
  const creating = ns === null;
  const fields = [
    ...(creating
      ? [{ name: 'bucket', label: 'Bucket name', required: true, hint: '3 to 63 characters of a-z, 0-9, "." and "-". The bucket does not have to exist yet.' }]
      : []),
    ...LISTS.map((list) => ({
      name: list.key,
      label: list.title,
      type: 'checkboxes',
      options: optionsOf(list, pool),
      value: (ns ? ns[list.key] : []).map(String),
    })),
  ];
  const res = await formModal({
    title: creating ? 'Create bucket namespace' : bucket === null ? 'Edit default namespace' : 'Edit namespace of ' + bucket,
    intro: 'The lists replace the lists of the default namespace completely. A bot may be in both bot lists.',
    submitLabel: creating ? 'Create' : 'Save',
    fields,
    onSubmit: async (v) => {
      const body = {};
      for (const list of LISTS) body[list.key] = v[list.key].map(Number);
      if (bucket === null) return api.namespaces.putDefault(body);
      const name = creating ? v.bucket.trim() : bucket;
      if (!BUCKET_NAME.test(name)) throw new Error('The bucket name must be 3 to 63 characters of a-z, 0-9, "." and "-"');
      return api.namespaces.putBucket(name, body);
    },
  });
  if (res) {
    toast('Namespace saved', 'ok');
    await reload();
  }
}

async function deleteNamespace(bucket, reload) {
  const ok = await confirmDialog({
    title: 'Delete namespace',
    message: `Delete the namespace of bucket ${bucket}? All objects of the bucket are erased permanently, and the bucket uses the default namespace afterwards.`,
    confirmLabel: 'Delete and erase',
    danger: true,
  });
  if (ok && (await attempt(() => api.namespaces.deleteBucket(bucket), 'Namespace deleted'))) await reload();
}

function card(ns, pool, usage, reload) {
  const bucket = ns.bucket;
  const counts = usage && usage.find((u) => u.bucket === bucket);
  return h(
    'section',
    { class: 'card' },
    h(
      'div',
      { class: 'page-head' },
      h('h2', {}, bucket === null ? 'Default' : bucket),
      h(
        'div',
        { class: 'toolbar' },
        button('Edit', { small: true, onClick: () => editNamespace(ns, bucket, pool, reload) }),
        bucket !== null && button('Delete', { small: true, kind: 'danger', onClick: () => deleteNamespace(bucket, reload) })
      )
    ),
    h('dl', { class: 'kv' }, LISTS.map((list) => [h('dt', {}, list.title), h('dd', {}, namesOf(list, ns[list.key], pool))])),
    counts
      ? h(
          'div',
          { class: 'stats' },
          stat('file groups', fmtNumber(counts.groups)),
          stat('groups missing a copy', fmtNumber(counts.groups_missing_copy), counts.groups_missing_copy ? 'warn' : ''),
          stat('hidden groups', fmtNumber(counts.hidden_groups), counts.hidden_groups ? 'warn' : '')
        )
      : null,
    ns.warnings.length ? h('ul', { class: 'warnings' }, ns.warnings.map((w) => h('li', {}, w))) : h('p', { class: 'muted' }, 'No warnings.'),
    h('p', { class: 'muted' }, 'Updated ' + fmtDate(ns.updated_at))
  );
}

function stat(label, value, kind) {
  return h('div', { class: 'stat' }, h('div', { class: 'stat-value' + (kind ? ' ' + kind : '') }, value), h('div', { class: 'stat-label' }, label));
}

export async function mount(root) {
  const body = h('div');

  async function load() {
    try {
      const [list, pool, usage] = await Promise.all([api.namespaces.list(), api.pool.overview(), api.storage.usage().catch(() => null)]);
      // The default namespace is first; the buckets follow in the order of the answer.
      body.replaceChildren(h('div', { class: 'grid' }, list.namespaces.map((ns) => card(ns, pool, usage && usage.namespaces, load))));
      createButton.onclick = () => editNamespace(null, '', pool, load);
    } catch (e) {
      body.replaceChildren(errorPanel(e));
    }
  }

  const createButton = button('Create bucket namespace', { kind: 'primary' });
  root.append(
    h('div', { class: 'page-head' }, h('h1', {}, 'Namespaces'), h('div', { class: 'toolbar' }, createButton, button('Refresh', { onClick: load }))),
    h('p', { class: 'muted' }, 'A namespace says which bots upload and forward, and which chats hold the data. A bucket without a namespace uses the default one.'),
    body
  );
  await load();
}
