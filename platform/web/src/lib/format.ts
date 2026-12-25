/**
 * Value formatters shared by the pages.
 *
 * These live outside components/ui.tsx on purpose. Vite's fast refresh only
 * preserves component state for a module that exports components alone, so a
 * single non-component export in the shared UI module costs a full reload of
 * every page that imports from it.
 */

/**
 * sessionParty says who a session belongs to: the person who signed in to the
 * portal, or for one made with the RustDesk client, how the device described
 * the other end.
 */
export function sessionParty(session: { user_email?: string; connected_from?: string }): string {
  return session.user_email ?? session.connected_from ?? '-';
}

/** formatDate renders an API timestamp, or a dash for absent and unparseable values. */
export function formatDate(value?: string): string {
  if (!value) return '-';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '-';
  return date.toLocaleString();
}

/** formatDuration renders a number of seconds the way a person would say it. */
export function formatDuration(seconds?: number | null): string {
  if (seconds === undefined || seconds === null) return '-';
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ${seconds % 60}s`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ${minutes % 60}m`;
  return `${Math.floor(hours / 24)}d ${hours % 24}h`;
}
