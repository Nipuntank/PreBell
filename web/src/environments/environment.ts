// Local dev. Auth is cookie-based against the Go API (docs/auth.md); no Supabase keys in the browser.
export const environment = {
  production: false,
  apiBase: 'http://localhost:8080',
};
