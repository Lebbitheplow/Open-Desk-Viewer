import type { AuthProviderProps } from 'react-oidc-context';
import { WebStorageStateStore } from 'oidc-client-ts';

/**
 * Keycloak owns authentication; the API only validates tokens. This is the
 * authorisation code flow with PKCE and no client secret, because the secret
 * would be readable by anyone with the browser's developer tools.
 */
export const oidcConfig: AuthProviderProps = {
  authority: import.meta.env.VITE_OIDC_ISSUER ?? '',
  client_id: import.meta.env.VITE_OIDC_CLIENT_ID ?? 'odv-portal',
  redirect_uri: `${window.location.origin}/callback`,
  post_logout_redirect_uri: window.location.origin,
  response_type: 'code',
  scope: 'openid profile email',

  // Keep the session in sessionStorage rather than localStorage: closing the
  // tab ends the session, which is the safer default for a fleet console on a
  // shared workstation.
  userStore: new WebStorageStateStore({ store: window.sessionStorage }),

  automaticSilentRenew: true,

  // Strip the code and state from the URL after the callback so a copied link
  // does not carry a single-use authorisation code.
  // Land back where the sign-in started. RequireAuth puts the page's path into
  // the sign-in state, and this restores it once Keycloak returns to /callback;
  // without it every deep link -- a device page, or a registration link sent to
  // a technician who is not signed in yet -- was dropped on the dashboard. The
  // router is told with a popstate, because it does not see replaceState.
  onSigninCallback: (user) => {
    const state = user?.state as { returnTo?: unknown } | undefined;
    window.history.replaceState({}, document.title, safeReturnPath(state?.returnTo));
    window.dispatchEvent(new PopStateEvent('popstate'));
  },
};

/** The sign-in state RequireAuth sends, so the user comes back to this page. */
export function returnHereState() {
  return { returnTo: window.location.pathname + window.location.search };
}

/**
 * Only a same-origin path is honoured, so the round trip through the identity
 * provider cannot be turned into an open redirect.
 */
export function safeReturnPath(returnTo: unknown): string {
  if (typeof returnTo !== 'string') return '/';
  if (!returnTo.startsWith('/') || returnTo.startsWith('//') || returnTo.startsWith('/\\')) return '/';
  if (returnTo === '/callback' || returnTo.startsWith('/callback?')) return '/';
  return returnTo;
}

/** isConfigured reports whether an issuer was supplied at build time. */
export const isConfigured = Boolean(import.meta.env.VITE_OIDC_ISSUER);
