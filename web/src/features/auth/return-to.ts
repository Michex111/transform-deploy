/** `return_to` comes from the address bar, so only a path on this site is followed. */
export function localPath(returnTo?: string): string {
  if (!returnTo || !returnTo.startsWith("/") || returnTo.startsWith("//") || /[\\\u0000-\u001f]/.test(returnTo)) return "/";
  return returnTo;
}

/** Pages the control plane serves itself: going there needs a full page load, not the router. */
export const isServerPath = (path: string) => /^\/(auth|protection|api)\//.test(path);

/** The full page load, in one place so tests can watch it. */
export const afterSignIn = { load: (url: string) => location.assign(url) };
