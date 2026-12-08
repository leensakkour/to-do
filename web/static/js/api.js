// api.js — one place that talks to the backend.
//
// WHY a wrapper instead of fetch() everywhere?
//  • consistent error handling (one place to translate HTTP → exceptions)
//  • consistent headers (JSON in, JSON out)
//  • global 401 handling (session expired → bounce to /login ONCE)

export class APIError extends Error {
  constructor(status, message, code, fields) {
    super(message);
    this.name = 'APIError';
    this.status = status;       // HTTP status (401, 422, …)
    this.code = code;           // machine code from the server
    this.fields = fields ?? {}; // { username: "taken", … } per-field errors
  }
}

/**
 * Perform a JSON request against the API.
 * @param {string} path   e.g. "/api/tasks"
 * @param {object} opts   { method, body }
 * @returns {Promise<any>} parsed JSON response
 * @throws {APIError} for non-2xx responses (and 401 redirects)
 */
export async function api(path, opts = {}) {
  const { method = 'GET', body } = opts;

  const headers = {};
  if (body !== undefined) headers['Content-Type'] = 'application/json';

  let res;
  try {
    // credentials: 'same-origin' sends cookies for same-origin requests —
    // our session cookie rides along automatically.
    res = await fetch(path, {
      method,
      headers,
      credentials: 'same-origin',
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
  } catch {
    // fetch rejects on NETWORK errors (server down, offline) — there is no
    // HTTP status to read, so we synthesize one.
    throw new APIError(0, 'Cannot reach the server. Is it running?', 'network');
  }

  if (res.status === 401 && !path.endsWith('/login')) {
    // Session gone: don't leave the user staring at a broken page.
    window.location.assign('/login');
    throw new APIError(401, 'Session expired', 'session_expired');
  }

  if (res.status === 204) return null; // 204 = success, no body

  let data = null;
  try { data = await res.json(); } catch { /* non-JSON body */ }

  if (!res.ok) {
    throw new APIError(
      res.status,
      data?.error ?? `Request failed (${res.status})`,
      data?.code,
      data?.fields,
    );
  }
  return data;
}

/** Show a banner message. type: 'error' | 'ok' */
export function showBanner(message, type = 'error') {
  const el = document.getElementById('banner');
  if (!el) return;
  el.textContent = message;
  el.classList.toggle('ok', type === 'ok');
  el.hidden = false;
  if (type === 'ok') {
    setTimeout(() => { el.hidden = true; }, 3500);
  }
}

/** Clear previously rendered field errors in `form`. */
export function clearFieldErrors(form) {
  form.querySelectorAll('.err').forEach((s) => { s.textContent = ''; });
}

/** Render server field errors (data.fields) into matching <small class="err">. */
export function renderFieldErrors(form, fields) {
  for (const [name, msg] of Object.entries(fields)) {
    const el = form.querySelector(`.err[data-for="${name}"]`);
    if (el) el.textContent = msg;
  }
}
