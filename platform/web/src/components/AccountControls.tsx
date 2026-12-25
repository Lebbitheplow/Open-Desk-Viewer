import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';

import { apiClient, type User } from '../lib/api';
import { ErrorNotice, Spinner } from './ui';

/**
 * The sign-in account behind one user: its state, and what to do when somebody
 * is locked out, has lost their phone, or should not be signed in any more.
 */
export function AccountControls({
  user,
  canManage,
  onTemporaryPassword,
}: {
  user: User;
  canManage: boolean;
  onTemporaryPassword: (password: string) => void;
}) {
  const queryClient = useQueryClient();
  const queryKey = ['account', user.id];
  const account = useQuery({ queryKey, queryFn: () => apiClient.getAccount(user.id), retry: false });
  const refresh = () => queryClient.invalidateQueries({ queryKey });

  const resetPassword = useMutation({
    mutationFn: () => apiClient.resetPassword(user.id),
    onSuccess: ({ temporary_password }) => {
      onTemporaryPassword(temporary_password);
      void refresh();
    },
  });
  const resetMfa = useMutation({ mutationFn: () => apiClient.resetMfa(user.id), onSuccess: refresh });
  const unlock = useMutation({ mutationFn: () => apiClient.unlockUser(user.id), onSuccess: refresh });
  const signOut = useMutation({ mutationFn: () => apiClient.signOutUser(user.id) });

  if (account.isLoading) return <Spinner label="Asking the identity provider" />;
  if (account.error) return <ErrorNotice error={account.error} />;
  if (!account.data) return null;

  const { enabled, mfa_enabled, mfa_pending, password_change_pending, locked_out } = account.data;
  const secondFactor = mfa_enabled ? 'On' : mfa_pending ? 'Asked for at next sign-in' : 'Off';
  const password = password_change_pending ? 'Must be changed at next sign-in' : 'Set';
  // Keycloak also reports a locked account as not enabled, so ask about that first.
  const locked = locked_out && user.active;
  const signIn = locked ? 'Locked after too many attempts' : enabled ? 'Allowed' : 'Disabled';

  const busy = resetPassword.isPending || resetMfa.isPending || unlock.isPending || signOut.isPending;
  const error = resetPassword.error ?? resetMfa.error ?? unlock.error ?? signOut.error;
  const button =
    'rounded-md border border-gray-300 bg-white px-2.5 py-1 text-xs font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-50';

  function confirmed(question: string, act: () => void) {
    if (window.confirm(question)) act();
  }

  return (
    <div>
      <dl className="flex flex-wrap gap-x-8 gap-y-2 text-sm">
        {[
          ['Sign-in', signIn],
          ['Password', password],
          ['Two-step sign-in', secondFactor],
        ].map(([label, value]) => (
          <div key={label}>
            <dt className="text-xs text-gray-500">{label}</dt>
            <dd className="text-gray-900">{value}</dd>
          </div>
        ))}
      </dl>
      {canManage && (
        <div className="mt-3 flex flex-wrap gap-2">
          <button
            type="button"
            disabled={busy}
            onClick={() =>
              confirmed(
                `Reset the password of ${user.email}? They are signed out everywhere and get a temporary password, which you pass on yourself.`,
                () => resetPassword.mutate(),
              )
            }
            className={button}
          >
            Reset password
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={() =>
              confirmed(
                `Remove the authenticator of ${user.email}? They are signed out everywhere and set up a new one when they next sign in. Make sure it is really them asking.`,
                () => resetMfa.mutate(),
              )
            }
            className={button}
          >
            Reset two-step sign-in
          </button>
          {locked_out && (
            <button type="button" disabled={busy} onClick={() => unlock.mutate()} className={button}>
              Unlock
            </button>
          )}
          <button type="button" disabled={busy} onClick={() => signOut.mutate()} className={button}>
            Sign out everywhere
          </button>
          {signOut.isSuccess && <span className="self-center text-xs text-green-700">Signed out</span>}
        </div>
      )}
      {error && (
        <div className="mt-3">
          <ErrorNotice error={error} />
        </div>
      )}
    </div>
  );
}
