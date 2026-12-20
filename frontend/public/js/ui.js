// Small DOM helpers: element builder, formatters, toasts, modal dialogs and a form dialog.
// Data is only ever inserted as text nodes, never as HTML.

/** Builds an element: h('div', {class: 'x', onClick: fn}, child, [children], 'text'). */
export function h(tag, attrs, ...children) {
  const node = document.createElement(tag);
  for (const [key, value] of Object.entries(attrs || {})) {
    if (value === undefined || value === null || value === false) continue;
    if (key === 'class') node.className = value;
    else if (key.startsWith('on') && typeof value === 'function') node.addEventListener(key.slice(2).toLowerCase(), value);
    else if (key === 'for' || key === 'list' || key.startsWith('aria-') || key === 'colspan') node.setAttribute(key, value === true ? '' : value);
    else if (key in node) node[key] = value;
    else node.setAttribute(key, value === true ? '' : value);
  }
  append(node, children);
  return node;
}

export function append(node, children) {
  for (const child of children) {
    if (child === null || child === undefined || child === false) continue;
    if (Array.isArray(child)) append(node, child);
    else if (child instanceof Node) node.append(child);
    else node.append(document.createTextNode(String(child)));
  }
  return node;
}

// ---- formatting ----

export function fmtBytes(n) {
  if (n === null || n === undefined) return '—';
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB'];
  let v = Number(n);
  let i = 0;
  while (Math.abs(v) >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return (i === 0 ? String(v) : v.toFixed(v >= 100 ? 0 : v >= 10 ? 1 : 2)) + ' ' + units[i];
}

export function fmtNumber(n) {
  return n === null || n === undefined ? '—' : Number(n).toLocaleString();
}

/** Formats a timestamp; Go's zero time and empty values show as a dash. */
export function fmtDate(s) {
  if (!s) return '—';
  const d = new Date(s);
  if (Number.isNaN(d.getTime()) || d.getUTCFullYear() < 1971) return '—';
  return d.toLocaleString();
}

export function fmtDuration(start, end) {
  if (!start || !end) return '—';
  const ms = new Date(end) - new Date(start);
  if (!Number.isFinite(ms) || ms < 0) return '—';
  const s = Math.round(ms / 1000);
  if (s < 60) return s + ' s';
  return Math.floor(s / 60) + ' min ' + (s % 60) + ' s';
}

export function truncate(s, n) {
  s = String(s ?? '');
  return s.length > n ? s.slice(0, n - 1) + '…' : s;
}

export function parseLines(text) {
  return String(text || '')
    .split(/[\n,]/)
    .map((s) => s.trim())
    .filter(Boolean);
}

/** The text of an error, with the validation problems of a 422 appended. */
export function errorText(err) {
  if (!err || typeof err !== 'object' || !('message' in err)) return String(err);
  let s = err.message;
  const d = err.details;
  if (Array.isArray(d) && d.length) {
    s += ' — ' + d.map((p) => (p && p.field ? `${p.field}: ${p.problem}` : typeof p === 'string' ? p : JSON.stringify(p))).join('; ');
  } else if (d && typeof d === 'object' && !Array.isArray(d)) {
    s += ' — ' + JSON.stringify(d);
  }
  return s;
}

// ---- small components ----

const BADGE_KIND = {
  active: 'ok', ok: 'ok', succeeded: 'ok', yes: 'ok',
  disabled: 'warn', draining: 'warn', pending: 'warn',
  running: 'info',
  dead: 'bad', failed: 'bad', bad: 'bad',
  deleted: 'muted',
};

export function badge(text, kind) {
  return h('span', { class: 'badge badge-' + (kind || BADGE_KIND[text] || 'neutral') }, text);
}

/** A health badge with the reason in the tooltip. */
export function healthBadge(health, reason) {
  const b = badge(health);
  if (reason) {
    b.title = reason;
    b.append(' · ' + reason);
  }
  return b;
}

export function button(label, { onClick, kind = '', small = false, type = 'button', disabled = false, title } = {}) {
  return h('button', { class: ['btn', kind, small ? 'small' : ''].filter(Boolean).join(' '), type, onClick, disabled, title }, label);
}

/** A table from column specs [{title, render(row), class}] and rows. */
export function table(columns, rows, emptyText = 'Nothing here yet.') {
  if (!rows.length) return h('p', { class: 'empty' }, emptyText);
  return h(
    'div',
    { class: 'table-wrap' },
    h(
      'table',
      {},
      h('thead', {}, h('tr', {}, columns.map((c) => h('th', { class: c.class }, c.title)))),
      h('tbody', {}, rows.map((row) => h('tr', {}, columns.map((c) => h('td', { class: c.class }, c.render(row))))))
    )
  );
}

/** A definition list from [label, value] pairs. */
export function details(pairs) {
  return h('dl', { class: 'kv' }, pairs.map(([k, v]) => [h('dt', {}, k), h('dd', {}, v === '' || v === null || v === undefined ? '—' : v)]));
}

export function copyButton(text, label = 'Copy') {
  const btn = button(label, {
    small: true,
    onClick: async () => {
      try {
        await navigator.clipboard.writeText(text);
        btn.textContent = 'Copied';
      } catch {
        btn.textContent = 'Copy failed';
      }
      setTimeout(() => (btn.textContent = label), 1500);
    },
  });
  return btn;
}

export function errorPanel(err) {
  return h('div', { class: 'panel panel-error' }, h('strong', {}, 'Request failed. '), errorText(err));
}

export function toast(message, kind = 'info') {
  const node = h('div', { class: 'toast toast-' + kind, role: 'status' }, message);
  document.getElementById('toasts').append(node);
  setTimeout(() => node.remove(), kind === 'error' ? 9000 : 3500);
}

/** Runs fn and reports the outcome with a toast; resolves true on success. */
export async function attempt(fn, okMessage) {
  try {
    await fn();
    if (okMessage) toast(okMessage, 'ok');
    return true;
  } catch (e) {
    toast(errorText(e), 'error');
    return false;
  }
}

// ---- dialogs ----

export function openModal({ title, content, wide = false, onClose }) {
  let closed = false;
  const backdrop = h('div', { class: 'backdrop' });
  const close = () => {
    if (closed) return;
    closed = true;
    document.removeEventListener('keydown', onKey);
    backdrop.remove();
    if (onClose) onClose();
  };
  const onKey = (e) => {
    if (e.key === 'Escape') close();
  };
  const box = h(
    'div',
    { class: 'modal' + (wide ? ' modal-wide' : ''), role: 'dialog', 'aria-modal': 'true', 'aria-label': title },
    h('div', { class: 'modal-head' }, h('h2', {}, title), h('button', { class: 'icon-btn', type: 'button', 'aria-label': 'Close', onClick: close }, '×')),
    h('div', { class: 'modal-body' }, content)
  );
  backdrop.append(box);
  backdrop.addEventListener('mousedown', (e) => {
    if (e.target === backdrop) close();
  });
  document.addEventListener('keydown', onKey);
  document.getElementById('modal-root').append(backdrop);
  const first = box.querySelector('input:not([disabled]):not([type=checkbox]), select, textarea');
  if (first) first.focus();
  return { close, box };
}

/** Resolves true when the person confirms. */
export function confirmDialog({ title = 'Confirm', message, confirmLabel = 'Confirm', danger = false }) {
  return new Promise((resolve) => {
    let modal;
    const finish = (v) => {
      resolve(v);
      if (modal) modal.close();
    };
    modal = openModal({
      title,
      onClose: () => resolve(false),
      content: h(
        'div',
        {},
        h('p', {}, message),
        h('div', { class: 'actions' }, button('Cancel', { onClick: () => finish(false) }), button(confirmLabel, { kind: danger ? 'danger' : 'primary', onClick: () => finish(true) }))
      ),
    });
  });
}

/** Shows read-only content with a Close button. */
export function infoDialog({ title, content, wide = false }) {
  let modal;
  modal = openModal({
    title,
    wide,
    content: h('div', {}, content, h('div', { class: 'actions' }, button('Close', { onClick: () => modal.close() }))),
  });
  return modal;
}

/**
 * A dialog with a form. fields: [{name, label, type, value, hint, placeholder, required, disabled, rows,
 * options, visibleIf}]. type is text (default), password, number, textarea, select, checkbox or checkboxes.
 * options are strings or {value, label}, or a function of the current values. onSubmit(values) may throw;
 * its message is shown in the dialog. Resolves with the result of onSubmit, or null when cancelled.
 */
export function formModal({ title, intro, fields, submitLabel = 'Save', danger = false, onSubmit }) {
  return new Promise((resolve) => {
    const values = {};
    const refreshers = [];
    let result = null;

    for (const f of fields) {
      values[f.name] = f.value !== undefined ? f.value : f.type === 'checkbox' ? false : f.type === 'checkboxes' ? [] : '';
    }

    const normalize = (opts) => opts.map((o) => (typeof o === 'string' ? { value: o, label: o } : o));
    const optionsOf = (f) => normalize(typeof f.options === 'function' ? f.options(values) : f.options || []);

    const errorBox = h('div', { class: 'form-error', hidden: true, role: 'alert' });
    const form = h('form', { class: 'form', novalidate: true });
    let modal;

    const fieldNodes = fields.map((f) => {
      const id = 'f-' + f.name + '-' + Math.random().toString(36).slice(2, 7);
      let control;

      if (f.type === 'select') {
        control = h('select', { id, disabled: f.disabled });
        const paint = () => {
          const opts = optionsOf(f);
          if (!opts.some((o) => o.value === values[f.name]) && opts.length) values[f.name] = opts[0].value;
          control.replaceChildren(...opts.map((o) => h('option', { value: o.value, selected: o.value === values[f.name] }, o.label)));
          control.value = values[f.name];
        };
        control.addEventListener('change', () => {
          values[f.name] = control.value;
          refresh();
        });
        refreshers.push(paint);
        paint();
      } else if (f.type === 'checkbox') {
        control = h('input', { id, type: 'checkbox', checked: Boolean(values[f.name]), disabled: f.disabled });
        control.addEventListener('change', () => {
          values[f.name] = control.checked;
          refresh();
        });
      } else if (f.type === 'checkboxes') {
        control = h('div', { class: 'checks', id });
        let lastKey = null;
        const paint = () => {
          const opts = optionsOf(f);
          const allowed = new Set(opts.map((o) => o.value));
          const key = opts.map((o) => o.value).join('|');
          // When the set of options changes, everything of the new set is ticked.
          if (lastKey !== null && key !== lastKey) values[f.name] = opts.map((o) => o.value);
          lastKey = key;
          values[f.name] = values[f.name].filter((v) => allowed.has(v));
          control.replaceChildren(
            ...opts.map((o) => {
              const box = h('input', { type: 'checkbox', checked: values[f.name].includes(o.value), disabled: f.disabled });
              box.addEventListener('change', () => {
                const set = new Set(values[f.name]);
                if (box.checked) set.add(o.value);
                else set.delete(o.value);
                values[f.name] = opts.map((x) => x.value).filter((v) => set.has(v));
                refresh();
              });
              return h('label', { class: 'check' }, box, ' ', o.label);
            })
          );
        };
        refreshers.push(paint);
        paint();
      } else if (f.type === 'textarea') {
        control = h('textarea', { id, rows: f.rows || 4, placeholder: f.placeholder, value: String(values[f.name]), disabled: f.disabled });
        control.addEventListener('input', () => {
          values[f.name] = control.value;
          refresh();
        });
      } else {
        control = h('input', {
          id,
          type: f.type || 'text',
          value: String(values[f.name]),
          placeholder: f.placeholder,
          disabled: f.disabled,
          autocomplete: f.type === 'password' ? 'off' : undefined,
        });
        control.addEventListener('input', () => {
          values[f.name] = control.value;
          refresh();
        });
      }

      const inline = f.type === 'checkbox';
      const wrapper = h(
        'div',
        { class: 'field' + (inline ? ' field-inline' : '') },
        inline ? [control, h('label', { for: id }, f.label)] : [h('label', { for: id }, f.label + (f.required ? ' *' : '')), control],
        f.hint ? h('small', { class: 'hint' }, f.hint) : null
      );
      return { f, wrapper };
    });

    function refresh() {
      for (const { f, wrapper } of fieldNodes) wrapper.hidden = f.visibleIf ? !f.visibleIf(values) : false;
      for (const paint of refreshers) paint();
    }

    const submitBtn = button(submitLabel, { kind: danger ? 'danger' : 'primary', type: 'submit' });
    const cancelBtn = button('Cancel', { onClick: () => modal.close() });
    form.append(
      ...(intro ? [h('p', { class: 'intro' }, intro)] : []),
      ...fieldNodes.map((n) => n.wrapper),
      errorBox,
      h('div', { class: 'actions' }, cancelBtn, submitBtn)
    );

    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      errorBox.hidden = true;
      for (const { f, wrapper } of fieldNodes) {
        const v = values[f.name];
        const empty = Array.isArray(v) ? v.length === 0 : typeof v === 'string' ? v.trim() === '' : false;
        if (f.required && !wrapper.hidden && empty) {
          errorBox.textContent = `${f.label} is required`;
          errorBox.hidden = false;
          return;
        }
      }
      submitBtn.disabled = true;
      cancelBtn.disabled = true;
      try {
        result = await onSubmit({ ...values });
        modal.close();
      } catch (err) {
        errorBox.textContent = errorText(err);
        errorBox.hidden = false;
        submitBtn.disabled = false;
        cancelBtn.disabled = false;
      }
    });

    refresh();
    modal = openModal({ title, content: form, onClose: () => resolve(result) });
  });
}
