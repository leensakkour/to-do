// auth.js — shared logic for the login and register pages.
// One file, two pages: it sniffs which form is present.
import { api, showBanner, clearFieldErrors, renderFieldErrors } from './api.js';

const loginForm = document.getElementById('login-form');
const registerForm = document.getElementById('register-form');

/** Disable the button while submitting → prevents double-submit races. */
function busy(form, on) {
  const btn = form.querySelector('button[type="submit"]');
  if (btn) btn.disabled = on;
}

// ---- login ---------------------------------------------------------------
loginForm?.addEventListener('submit', async (e) => {
  e.preventDefault(); // stop the browser's native form POST (we use fetch)
  clearFieldErrors(loginForm);

  const fd = new FormData(loginForm);
  const payload = {
    login: String(fd.get('login') ?? '').trim(),
    password: String(fd.get('password') ?? ''),
  };

  busy(loginForm, true);
  try {
    await api('/api/auth/login', { method: 'POST', body: payload });
    // Success → hard navigation to a FRESH page load (clean state, no
    // stale module data). Same as a traditional redirect.
    window.location.assign('/');
  } catch (err) {
    if (err.status === 401) {
      showBanner('Invalid username or password.');
    } else if (err.status === 422) {
      renderFieldErrors(loginForm, err.fields);
    } else {
      showBanner(err.message);
    }
    busy(loginForm, false);
  }
});

// ---- register ------------------------------------------------------------
registerForm?.addEventListener('submit', async (e) => {
  e.preventDefault();
  clearFieldErrors(registerForm);

  const fd = new FormData(registerForm);
  const payload = {
    username: String(fd.get('username') ?? '').trim().toLowerCase(),
    email: String(fd.get('email') ?? '').trim().toLowerCase(),
    password: String(fd.get('password') ?? ''),
  };

  // Client-side pre-checks are UX, not security (the server re-validates).
  const errs = {};
  if (!/^[a-z0-9_]{3,50}$/.test(payload.username)) {
    errs.username = '3-50 chars: lowercase letters, digits, underscore';
  }
  if (!/^[^@\s]+@[^@\s]+\.[a-z]{2,}$/i.test(payload.email)) {
    errs.email = 'Enter a valid email';
  }
  if (payload.password.length < 8) errs.password = 'At least 8 characters';
  if (Object.keys(errs).length) {
    renderFieldErrors(registerForm, errs);
    return;
  }

  busy(registerForm, true);
  try {
    // The API logs us in as part of registering (sets the session cookie),
    // so we can go straight to the app.
    await api('/api/auth/register', { method: 'POST', body: payload });
    window.location.assign('/');
  } catch (err) {
    if (err.status === 409) {
      showBanner('That username or email is already taken.');
      renderFieldErrors(registerForm, {
        username: 'taken', email: 'taken',
      });
    } else if (err.status === 422) {
      renderFieldErrors(registerForm, err.fields);
    } else {
      showBanner(err.message);
    }
    busy(registerForm, false);
  }
});
