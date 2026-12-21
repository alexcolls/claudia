// LoginRequired means the session ended. By the time it's thrown, app.js is already showing
// the login page, so there's nothing to report.
export class LoginRequired extends Error {
  constructor() { super("Please log in"); }
}

// api calls the server and returns its JSON.
export async function api(path, opts = {}) {
  const init = { method: opts.method || "GET", headers: {} };
  if (opts.body !== undefined) {
    init.headers["Content-Type"] = "application/json";
    init.body = JSON.stringify(opts.body);
  }
  const res = await fetch("/api" + path, init);
  let data = null;
  try { data = await res.json(); } catch { /* an empty or non-JSON body */ }
  if (res.status === 401 && path !== "/login") {
    window.dispatchEvent(new Event("loginrequired"));
    throw new LoginRequired();
  }
  if (!res.ok) throw new Error((data && data.error) || "Request failed (" + res.status + ")");
  return data;
}
