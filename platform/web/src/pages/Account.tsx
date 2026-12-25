import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useAuth } from 'react-oidc-context';

import { returnHereState } from '../auth/config';
import { apiClient } from '../lib/api';
import { Card, ErrorNotice, PageHeader, Spinner } from '../components/ui';

/** The signed-in person's own account. */
export default function Account() {
  const auth = useAuth();
  const queryClient = useQueryClient();
  const me = useQuery({ queryKey: ['me'], queryFn: () => apiClient.getMe() });

  const signOut = useMutation({
    mutationFn: (id: number) => apiClient.signOutUser(id),
    onSuccess: async () => {
      queryClient.clear();
      await auth.signoutRedirect();
    },
  });

  // The identity provider owns the password and the second factor, so it is the
  // one that asks for them. The portal never sees either.
  const change = (action: 'UPDATE_PASSWORD' | 'CONFIGURE_TOTP') =>
    void auth.signinRedirect({
      state: returnHereState(),
      extraQueryParams: { kc_action: action },
    });

  if (me.isLoading) return <Spinner label="Loading your account" />;
  if (me.error) return <ErrorNotice error={me.error} />;
  if (!me.data) return null;

  const button =
    'rounded-md border border-gray-300 px-3 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-50';

  return (
    <>
      <PageHeader title="Your account" />
      <Card className="max-w-2xl divide-y divide-gray-200">
        <dl className="grid grid-cols-2 gap-y-2 p-5 text-sm">
          <dt className="text-gray-500">Name</dt>
          <dd className="text-gray-900">{me.data.display_name}</dd>
          <dt className="text-gray-500">Email</dt>
          <dd className="text-gray-900">{me.data.email}</dd>
          <dt className="text-gray-500">Roles</dt>
          <dd className="text-gray-900">{me.data.roles.join(', ') || 'None'}</dd>
        </dl>
        <Row title="Password" detail="You will be asked to confirm your current sign-in first.">
          <button type="button" onClick={() => change('UPDATE_PASSWORD')} className={button}>
            Change password
          </button>
        </Row>
        <Row
          title="Two-step sign-in"
          detail="Adds a code from an authenticator app to your password. An administrator can remove it if you lose the phone."
        >
          <button type="button" onClick={() => change('CONFIGURE_TOTP')} className={button}>
            Set up authenticator
          </button>
        </Row>
        <Row
          title="Sign out everywhere"
          detail="Ends every session of yours, on every device, and closes any remote screen you have open."
        >
          <button
            type="button"
            disabled={signOut.isPending}
            onClick={() => signOut.mutate(me.data.id)}
            className={button}
          >
            Sign out everywhere
          </button>
        </Row>
      </Card>
      {signOut.error && (
        <div className="mt-4 max-w-2xl">
          <ErrorNotice error={signOut.error} />
        </div>
      )}
    </>
  );
}

function Row({
  title,
  detail,
  children,
}: {
  title: string;
  detail: string;
  children: React.ReactNode;
}) {
  return (
    <div className="flex items-center justify-between gap-4 p-5">
      <div>
        <h2 className="text-sm font-medium text-gray-900">{title}</h2>
        <p className="mt-1 text-sm text-gray-500">{detail}</p>
      </div>
      <div className="shrink-0">{children}</div>
    </div>
  );
}
