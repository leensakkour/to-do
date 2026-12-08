// app.js — the task list UI.
// Vanilla ES modules: import/export, no bundler, no framework.
import { api, showBanner, clearFieldErrors, renderFieldErrors } from './api.js';

const PRIORITY = { 1: 'Low', 2: 'Medium', 3: 'High', 4: 'Urgent' };

const els = {
  username: document.getElementById('username'),
  logout: document.getElementById('logout-btn'),
  form: document.getElementById('add-form'),
  list: document.getElementById('task-list'),
  empty: document.getElementById('empty-state'),
  loading: document.getElementById('loading'),
  stats: document.getElementById('stats'),
  sort: document.getElementById('sort'),
  order: document.getElementById('order-btn'),
  completed: document.getElementById('completed-filter'),
  from: document.getElementById('from'),
  to: document.getElementById('to'),
  reset: document.getElementById('reset-btn'),
};

// View state → mirrored into query params on every reload.
const view = {
  sort: 'priority',
  order: 'desc',
  completed: '',
  from: '',
  to: '',
};

// ---------------------------------------------------------------------------
// Session
// ---------------------------------------------------------------------------
async function loadMe() {
  const { user } = await api('/api/auth/me'); // 401 → auto-redirect in api.js
  els.username.textContent = user.username;
  els.username.title = user.email;
}

els.logout.addEventListener('click', async () => {
  try { await api('/api/auth/logout', { method: 'POST' }); } finally {
    // Always leave, even if the call failed: we want to be logged out.
    window.location.assign('/login');
  }
});

// ---------------------------------------------------------------------------
// Loading tasks (server-side sort & filter)
// ---------------------------------------------------------------------------
async function loadTasks() {
  els.loading.hidden = false;

  const qs = new URLSearchParams();
  if (view.sort) qs.set('sort', view.sort);
  qs.set('order', view.order);            // asc | desc
  if (view.completed) qs.set('completed', view.completed);
  if (view.from) qs.set('from', view.from);
  if (view.to) qs.set('to', view.to);

  try {
    const data = await api(`/api/tasks?${qs}`);
    render(data.tasks);
  } catch (err) {
    if (err.status !== 401) showBanner(err.message);
  } finally {
    els.loading.hidden = true;
  }
}

// ---------------------------------------------------------------------------
// Rendering
// ---------------------------------------------------------------------------
function render(tasks) {
  els.list.textContent = ''; // clear (textContent is faster & safer than innerHTML)

  const done = tasks.filter((t) => t.completed).length;
  els.stats.textContent = tasks.length
    ? `${tasks.length - done} open · ${done} completed`
    : '';

  els.empty.hidden = tasks.length !== 0;

  for (const task of tasks) {
    els.list.appendChild(taskCard(task));
  }
}

function taskCard(t) {
  const li = document.createElement('li');
  li.className = 'task' + (t.completed ? ' done' : '');
  li.dataset.priority = t.priority;       // drives the colored stripe (CSS)
  li.dataset.id = t.id;

  // ---- checkbox (toggle completed) ----
  const check = document.createElement('label');
  check.className = 'task-check';
  const cb = document.createElement('input');
  cb.type = 'checkbox';
  cb.checked = t.completed;
  cb.setAttribute('aria-label', `Mark "${t.title}" as ${t.completed ? 'not completed' : 'completed'}`);
  cb.addEventListener('change', async () => {
    cb.disabled = true;
    try {
      await api(`/api/tasks/${t.id}/toggle`, { method: 'POST' });
      await loadTasks(); // re-render in new sort position
    } catch (err) {
      cb.checked = !cb.checked; // roll back optimistic UI
      showBanner(err.message);
      cb.disabled = false;
    }
  });
  check.appendChild(cb);

  // ---- main content ----
  const main = document.createElement('div');
  main.className = 'task-main';

  const title = document.createElement('p');
  title.className = 'task-title';
  title.textContent = t.title;             // textContent = no HTML injection
  main.appendChild(title);

  if (t.description) {
    const desc = document.createElement('p');
    desc.className = 'task-desc';
    desc.textContent = t.description;
    main.appendChild(desc);
  }

  // ---- metadata: priority badge + due date ----
  const meta = document.createElement('div');
  meta.className = 'task-meta';

  const badge = document.createElement('span');
  badge.className = 'badge';
  badge.dataset.p = t.priority;
  badge.textContent = PRIORITY[t.priority] ?? `P${t.priority}`;
  meta.appendChild(badge);

  if (t.due_at) {
    const due = document.createElement('span');
    due.className = 'due ' + dueClass(t);
    due.textContent = '🕒 ' + formatDue(t.due_at);
    due.title = new Date(t.due_at).toLocaleString();
    meta.appendChild(due);
  }

  const created = document.createElement('span');
  created.textContent = 'created ' + formatDate(t.created_at);
  created.title = new Date(t.created_at).toLocaleString();
  meta.appendChild(created);

  main.appendChild(meta);

  // ---- actions ----
  const actions = document.createElement('div');
  actions.className = 'task-actions';

  const editBtn = button('Edit', 'btn btn-ghost');
  editBtn.addEventListener('click', () => openEdit(li, t));

  const delBtn = button('Delete', 'btn btn-danger-soft');
  delBtn.addEventListener('click', async () => {
    // window.confirm: blocking, but honest — destructive actions deserve a
    // deliberate second click. (A modal dialog is the nicer alternative.)
    if (!confirm(`Delete "${t.title}"? This cannot be undone.`)) return;
    delBtn.disabled = true;
    try {
      await api(`/api/tasks/${t.id}`, { method: 'DELETE' });
      li.remove();                            // instant feedback, no reload
      updateStatsAfterDelete();
      showBanner('Task deleted.', 'ok');
    } catch (err) {
      showBanner(err.message);
      delBtn.disabled = false;
    }
  });

  actions.append(editBtn, delBtn);

  li.append(check, main, actions);
  return li;
}

function button(label, cls) {
  const b = document.createElement('button');
  b.type = 'button';
  b.className = cls;
  b.textContent = label;
  return b;
}

function updateStatsAfterDelete() {
  const total = els.list.children.length;
  if (total === 0) els.empty.hidden = false;
  const done = els.list.querySelectorAll('.task.done').length;
  els.stats.textContent = total ? `${total - done} open · ${done} completed` : '';
}

// ---------------------------------------------------------------------------
// Inline editing (replaces the card's content with a form)
// ---------------------------------------------------------------------------
function openEdit(li, t) {
  li.textContent = '';

  const form = document.createElement('form');
  form.className = 'edit-form';
  form.noValidate = true;

  const titleField = field('Title', 'input');
  titleField.input.value = t.title;
  titleField.input.maxLength = 200;

  const descField = field('Details', 'textarea');
  descField.input.value = t.description;

  const prioField = field('Priority', 'select');
  for (const [v, label] of Object.entries(PRIORITY)) {
    const opt = document.createElement('option');
    opt.value = v;
    opt.textContent = label;
    if (Number(v) === t.priority) opt.selected = true;
    prioField.input.appendChild(opt);
  }

  const dueField = field('Due date & time', 'input');
  dueField.input.type = 'datetime-local';
  if (t.due_at) dueField.input.value = toLocalInput(t.due_at);

  const actions = document.createElement('div');
  actions.className = 'edit-actions';
  const save = button('Save', 'btn btn-primary');
  const cancel = button('Cancel', 'btn btn-ghost');
  actions.append(save, cancel);

  form.append(
    wrap(titleField, 'field-wide'),
    wrap(descField, 'field-wide'),
    wrap(prioField), wrap(dueField),
    actions,
  );

  cancel.addEventListener('click', (e) => {
    e.preventDefault();
    li.replaceWith(taskCard(t));             // restore original card
  });

  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    clearFieldErrors(form);

    const title = titleField.input.value.trim();
    const priority = Number(prioField.input.value);
    if (!title) { renderFieldErrors(form, { title: 'Required' }); return; }

    // Build the PATCH body — ONLY changed semantics matter:
    // due_at: null clears it (server distinguishes null from absent).
    const body = {
      title,
      description: descField.input.value.trim(),
      priority,
      due_at: dueField.input.value
        ? new Date(dueField.input.value).toISOString()
        : null,
    };

    save.disabled = true;
    try {
      const { task } = await api(`/api/tasks/${t.id}`, { method: 'PATCH', body });
      li.replaceWith(taskCard(task));
      showBanner('Task updated.', 'ok');
    } catch (err) {
      if (err.status === 422) renderFieldErrors(form, err.fields);
      else showBanner(err.message);
      save.disabled = false;
    }
  });

  li.appendChild(form);
  titleField.input.focus();                 // keyboard users land in the form
}

function field(label, tag) {
  const wrapEl = document.createElement('label');
  wrapEl.className = 'field';
  const span = document.createElement('span');
  span.textContent = label;
  const input = document.createElement(tag === 'select' ? 'select' : tag);
  const err = document.createElement('small');
  err.className = 'err';
  wrapEl.append(span, input, err);
  return { wrap: wrapEl, input, err };
}

function wrap(f, extra) {
  if (extra) f.wrap.classList.add(extra);
  return f.wrap;
}

// ---------------------------------------------------------------------------
// Add task
// ---------------------------------------------------------------------------
els.form.addEventListener('submit', async (e) => {
  e.preventDefault();
  clearFieldErrors(els.form);

  const fd = new FormData(els.form);
  const title = String(fd.get('title') ?? '').trim();
  if (!title) { renderFieldErrors(els.form, { title: 'Required' }); return; }

  const dueLocal = String(fd.get('due_at') ?? '');
  const payload = {
    title,
    description: String(fd.get('description') ?? '').trim(),
    priority: Number(fd.get('priority')),
    // datetime-local gives "2026-01-15T17:30" (LOCAL time, no zone).
    // new Date(...) interprets it in the user's zone; toISOString() sends
    // UTC — the only unambiguous wire format. Server stores TIMESTAMPTZ.
    due_at: dueLocal ? new Date(dueLocal).toISOString() : null,
  };

  const submit = els.form.querySelector('button[type="submit"]');
  submit.disabled = true;
  try {
    await api('/api/tasks', { method: 'POST', body: payload });
    els.form.reset();                        // clear inputs for the next one
    els.form.querySelector('[name="priority"]').value = '2';
    showBanner('Task added ✓', 'ok');
    await loadTasks();
  } catch (err) {
    if (err.status === 422) renderFieldErrors(els.form, err.fields);
    else showBanner(err.message);
  } finally {
    submit.disabled = false;
  }
});

// ---------------------------------------------------------------------------
// View controls — every change reloads from the server
// ---------------------------------------------------------------------------
els.sort.addEventListener('change', () => { view.sort = els.sort.value; loadTasks(); });

els.order.addEventListener('click', () => {
  view.order = view.order === 'desc' ? 'asc' : 'desc';
  const desc = view.order === 'desc';
  els.order.textContent = desc ? 'Descending ↓' : 'Ascending ↑';
  els.order.dataset.order = view.order;
  els.order.setAttribute('aria-pressed', String(desc));
  loadTasks();
});

els.completed.addEventListener('change', () => {
  view.completed = els.completed.value;
  loadTasks();
});

// Date filtering: fire on "change" (date picked), not every keystroke.
els.from.addEventListener('change', () => { view.from = els.from.value; loadTasks(); });
els.to.addEventListener('change', () => { view.to = els.to.value; loadTasks(); });

els.reset.addEventListener('click', () => {
  Object.assign(view, { sort: 'priority', order: 'desc', completed: '', from: '', to: '' });
  els.sort.value = 'priority';
  els.order.textContent = 'Descending ↓';
  els.completed.value = '';
  els.from.value = '';
  els.to.value = '';
  loadTasks();
});

// ---------------------------------------------------------------------------
// Date formatting helpers
// ---------------------------------------------------------------------------
function formatDate(iso) {
  return new Date(iso).toLocaleDateString(undefined, {
    month: 'short', day: 'numeric',
  });
}

function formatDue(iso) {
  const d = new Date(iso);
  const now = new Date();
  const sameDay = d.toDateString() === now.toDateString();
  if (sameDay) {
    return 'today ' + d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
  }
  return d.toLocaleString(undefined, {
    month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit',
  });
}

function dueClass(t) {
  const due = new Date(t.due_at);
  const now = new Date();
  if (due < now) return 'overdue';
  // "soon" = within 24h
  if (due - now < 24 * 60 * 60 * 1000) return 'soon';
  return '';
}

// "2026-01-15T17:30" for datetime-local input, in the USER's local zone.
function toLocalInput(iso) {
  const d = new Date(iso);
  const pad = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}` +
         `T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

// ---------------------------------------------------------------------------
// Boot
// ---------------------------------------------------------------------------
(async function init() {
  try {
    await loadMe();
    await loadTasks();
  } catch {
    /* loadMe already redirected on 401; nothing else to do */
  }
})();
