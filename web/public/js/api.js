// Calls of the API /api/v1. Writes send the CSRF header; errors become
// ApiError with the code and translation key of the server.
export class ApiError extends Error {
  constructor(status, code, message) { super(message); this.status = status; this.code = code; }
}

/** Set by fresh.js: asks the person to confirm who they are; resolves to true when that worked. */
export const fresh = { ask: null };

/** Sends a request; when the server wants a fresh login first, the person confirms and it is sent again. */
export async function api(method, path, body, headers = {}) {
  for (let again = false; ; again = true) {
    try { return await send(method, path, body, headers); } catch (e) {
      if (e.code !== 'fresh_login' || !fresh.ask || !(await fresh.ask(again))) throw e;
    }
  }
}

async function send(method, path, body, headers) {
  const opts = { method, headers: { 'X-Requested-With': 'serverinventory', ...headers }, credentials: 'same-origin' };
  if (body !== undefined) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = typeof body === 'string' ? body : JSON.stringify(body);
  }
  let res;
  try {
    res = await fetch('/api/v1' + path, opts);
  } catch {
    throw new ApiError(0, 'offline', 'err.offline');
  }
  const type = res.headers.get('content-type') || '';
  const data = type.includes('json') ? await res.json() : await res.text();
  if (!res.ok) {
    const e = (data && data.error) || {};
    throw new ApiError(res.status, e.code || 'internal', e.message || 'err.internal');
  }
  return data;
}

export const get = (p) => api('GET', p);
export const post = (p, b, hd) => api('POST', p, b ?? {}, hd);
export const put = (p, b) => api('PUT', p, b);
export const del = (p) => api('DELETE', p);
