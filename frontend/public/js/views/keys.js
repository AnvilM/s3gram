// Access keys of the S3 endpoint (iam): list, create, inspect and edit, enable/disable, delete.
import * as api from '../api.js';
import { h, badge, button, confirmDialog, copyButton, errorPanel, fmtDate, formModal, infoDialog, attempt, parseLines, table, toast } from '../ui.js';

const MODES = ['read-write', 'read-only'];
const STATUSES = ['active', 'disabled'];

const scopeText = (k) => (k.all_buckets ? 'all buckets' : k.buckets.join(', '));

function scopeFields(all, buckets) {
  return [
    { name: 'all_buckets', type: 'checkbox', label: 'Access to all buckets', value: all },
    {
      name: 'buckets',
      type: 'textarea',
      label: 'Buckets',
      rows: 4,
      value: buckets.join('\n'),
      visibleIf: (v) => !v.all_buckets,
      hint: 'One bucket name per line (or comma separated).',
    },
  ];
}

function showSecret(key) {
  infoDialog({
    title: 'Access key created',
    content: h(
      'div',
      {},
      h('p', { class: 'warn-text' }, 'Copy the secret now. It is shown only once and cannot be retrieved later.'),
      h('dl', { class: 'kv' }, h('dt', {}, 'Access key ID'), h('dd', {}, h('code', {}, key.access_key_id), ' ', copyButton(key.access_key_id)), h('dt', {}, 'Secret access key'), h('dd', {}, h('code', {}, key.secret_access_key), ' ', copyButton(key.secret_access_key)))
    ),
  });
}

async function createKey(reload) {
  const created = await formModal({
    title: 'Create access key',
    submitLabel: 'Create',
    fields: [
      { name: 'name', label: 'Name', required: true, hint: '1 to 100 characters.' },
      { name: 'mode', label: 'Mode', type: 'select', options: MODES, value: 'read-write' },
      ...scopeFields(true, []),
    ],
    onSubmit: (v) =>
      api.keys.create({ name: v.name.trim(), mode: v.mode, all_buckets: v.all_buckets, buckets: v.all_buckets ? [] : parseLines(v.buckets) }),
  });
  if (created) {
    showSecret(created);
    reload();
  }
}

async function editKey(summary, reload) {
  let key;
  try {
    key = await api.keys.get(summary.access_key_id);
  } catch (e) {
    toast(e.message, 'error');
    return;
  }
  const done = await formModal({
    title: 'Edit access key ' + key.access_key_id,
    fields: [
      { name: 'name', label: 'Name', required: true, value: key.name },
      { name: 'status', label: 'Status', type: 'select', options: STATUSES, value: key.status },
      { name: 'mode', label: 'Mode', type: 'select', options: MODES, value: key.mode },
      ...scopeFields(key.all_buckets, key.buckets),
    ],
    onSubmit: async (v) => {
      const body = {};
      if (v.name.trim() !== key.name) body.name = v.name.trim();
      if (v.status !== key.status) body.status = v.status;
      if (v.mode !== key.mode) body.mode = v.mode;
      const buckets = v.all_buckets ? [] : parseLines(v.buckets);
      if (v.all_buckets !== key.all_buckets || buckets.join('\n') !== key.buckets.join('\n')) {
        body.all_buckets = v.all_buckets;
        body.buckets = buckets;
      }
      if (!Object.keys(body).length) return 'unchanged';
      await api.keys.patch(key.access_key_id, body);
      return 'saved';
    },
  });
  if (done === 'saved') {
    toast('Access key updated', 'ok');
    reload();
  } else if (done === 'unchanged') {
    toast('Nothing to change');
  }
}

export async function mount(root) {
  const body = h('div');
  async function reload() {
    try {
      const { items } = await api.keys.list();
      body.replaceChildren(
        table(
          [
            { title: 'Access key ID', render: (k) => h('code', {}, k.access_key_id) },
            { title: 'Name', render: (k) => k.name },
            { title: 'Status', render: (k) => badge(k.status) },
            { title: 'Mode', render: (k) => k.mode },
            { title: 'Buckets', render: (k) => scopeText(k) },
            { title: 'Created', render: (k) => fmtDate(k.created_at) },
            { title: 'Updated', render: (k) => fmtDate(k.updated_at) },
            {
              title: '',
              class: 'actions-col',
              render: (k) =>
                h(
                  'div',
                  { class: 'row-actions' },
                  button('Edit', { small: true, onClick: () => editKey(k, reload) }),
                  button(k.status === 'active' ? 'Disable' : 'Enable', {
                    small: true,
                    onClick: async () => {
                      if (await attempt(() => api.keys.patch(k.access_key_id, { status: k.status === 'active' ? 'disabled' : 'active' }), 'Status changed')) reload();
                    },
                  }),
                  button('Delete', {
                    small: true,
                    kind: 'danger',
                    onClick: async () => {
                      const ok = await confirmDialog({
                        title: 'Delete access key',
                        message: `Delete the access key ${k.access_key_id} (${k.name})? Clients that use it lose access at once.`,
                        confirmLabel: 'Delete',
                        danger: true,
                      });
                      if (ok && (await attempt(() => api.keys.remove(k.access_key_id), 'Access key deleted'))) reload();
                    },
                  })
                ),
            },
          ],
          items,
          'No access keys.'
        )
      );
    } catch (e) {
      body.replaceChildren(errorPanel(e));
    }
  }
  root.append(
    h('div', { class: 'page-head' }, h('h1', {}, 'Access keys'), h('div', { class: 'toolbar' }, button('Refresh', { onClick: reload }), button('Create key', { kind: 'primary', onClick: () => createKey(reload) }))),
    h('p', { class: 'muted' }, 'Keys that S3 clients sign their requests with. The secret of a key is shown only when it is created.'),
    body
  );
  await reload();
}
