import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { apiClient, type User } from '../lib/api';
import {
  Card,
  EmptyState,
  ErrorNotice,
  PageHeader,
  Pagination,
  Spinner,
} from '../components/ui';
import { UserRow } from '../components/UserRow';
import { useMe } from '../lib/useMe';

const ADMINISTRATOR = 'Administrator';

export default function Users() {
  const [opened, setOpened] = useState<number | null>(null);
  const [search, setSearch] = useState('');
  const [current, setCurrent] = useState(1);
  const [creating, setCreating] = useState(false);
  // The temporary password is returned once and is readable nowhere else, so
  // it stays on screen until the administrator dismisses it.
  const [handover, setHandover] = useState<{ email: string; password: string } | null>(null);
  const queryClient = useQueryClient();

  // The roles come from the API. Hardcoding them here is what produced a
  // "Manager" button that always failed with "unknown role": the seeded role is
  // "Support Manager", and nothing compared the two lists.
  const settings = useQuery({
    queryKey: ['settings'],
    queryFn: () => apiClient.getSettings(),
    staleTime: 5 * 60 * 1000,
  });
  const { can } = useMe();
  const administer = can('administer');
  // Only an administrator may make another one, or touch one's account.
  const roles = (settings.data?.roles ?? []).filter(
    (role) => role !== ADMINISTRATOR || can('manage_administrators'),
  );
  const mayManage = (user: User) =>
    administer && (!user.roles.includes(ADMINISTRATOR) || can('manage_administrators'));

  const { data, isLoading, error } = useQuery({
    queryKey: ['users', search, current],
    queryFn: () => apiClient.getUsers({ q: search || undefined, current, pageSize: 20 }),
  });

  const invalidate = () => queryClient.invalidateQueries({ queryKey: ['users'] });

  const setActive = useMutation({
    mutationFn: ({ id, active }: { id: number; active: boolean }) =>
      apiClient.setUserActive(id, active),
    onSuccess: invalidate,
  });

  const grant = useMutation({
    mutationFn: ({ id, role }: { id: number; role: string }) => apiClient.grantRole(id, role),
    onSuccess: invalidate,
  });

  const revoke = useMutation({
    mutationFn: ({ id, role }: { id: number; role: string }) => apiClient.revokeRole(id, role),
    onSuccess: invalidate,
  });

  const create = useMutation({
    mutationFn: (body: { email: string; display_name?: string; role?: string }) =>
      apiClient.createUser(body),
    onSuccess: (user) => {
      setCreating(false);
      setHandover({ email: user.email, password: user.temporary_password });
      void invalidate();
    },
  });

  const remove = useMutation({
    mutationFn: (id: number) => apiClient.deleteUser(id),
    onSuccess: invalidate,
  });

  const failure = setActive.error ?? remove.error ?? grant.error ?? revoke.error;

  return (
    <>
      <PageHeader
        title="Users"
        description="Deactivating a user takes effect on their next request, not at their next sign-in. Deactivating or removing one also rotates the connection password of every device they could reach, in force at each device's next heartbeat."
        action={
          administer && (
            <button
              type="button"
              onClick={() => setCreating((v) => !v)}
              className="rounded-md bg-indigo-600 px-3 py-2 text-sm font-medium text-white hover:bg-indigo-500"
            >
              {creating ? 'Cancel' : 'New user'}
            </button>
          )
        }
      />

      {creating && (
        <Card className="mb-6 p-5">
          <form
            onSubmit={(event) => {
              event.preventDefault();
              const form = new FormData(event.currentTarget);
              create.mutate({
                email: String(form.get('email') ?? ''),
                display_name: String(form.get('display_name') ?? '') || undefined,
                role: String(form.get('role') ?? '') || undefined,
              });
            }}
            className="flex flex-wrap items-end gap-3"
          >
            <label className="text-sm">
              <span className="mb-1 block text-gray-600">Email</span>
              <input
                name="email"
                type="email"
                required
                className="rounded-md border border-gray-300 px-3 py-2 text-sm"
              />
            </label>
            <label className="text-sm">
              <span className="mb-1 block text-gray-600">Display name</span>
              <input
                name="display_name"
                className="rounded-md border border-gray-300 px-3 py-2 text-sm"
              />
            </label>
            <label className="text-sm">
              <span className="mb-1 block text-gray-600">Role</span>
              <select name="role" className="rounded-md border border-gray-300 px-3 py-2 text-sm">
                <option value="">No role yet</option>
                {roles.map((role) => (
                  <option key={role} value={role}>
                    {role}
                  </option>
                ))}
              </select>
            </label>
            <button
              type="submit"
              disabled={create.isPending}
              className="rounded-md bg-indigo-600 px-3 py-2 text-sm font-medium text-white hover:bg-indigo-500 disabled:opacity-50"
            >
              Create
            </button>
            <p className="w-full text-xs text-gray-500">
              Creates the sign-in account as well as the portal user. You will be shown a temporary
              password once, to hand over yourself; the person must change it when they first sign
              in.
            </p>
          </form>
          {create.error && (
            <div className="mt-3">
              <ErrorNotice error={create.error} />
            </div>
          )}
        </Card>
      )}

      {handover && (
        <Card className="mb-6 border-l-4 border-amber-400 p-5">
          <p className="text-sm text-gray-800">
            Temporary password for <span className="font-medium">{handover.email}</span>. This is
            shown once and cannot be retrieved again.
          </p>
          <code className="mt-2 block select-all rounded bg-gray-100 px-3 py-2 font-mono text-sm">
            {handover.password}
          </code>
          <button
            type="button"
            onClick={() => setHandover(null)}
            className="mt-3 rounded-md border border-gray-300 px-2.5 py-1 text-xs font-medium text-gray-700 hover:bg-gray-50"
          >
            I have handed it over
          </button>
        </Card>
      )}

      <input
        type="search"
        aria-label="Search users"
        placeholder="Search by name or email"
        value={search}
        onChange={(event) => {
          setSearch(event.target.value);
          setCurrent(1);
        }}
        className="mb-4 w-72 rounded-md border border-gray-300 px-3 py-2 text-sm"
      />

      {isLoading && <Spinner label="Loading users" />}
      {error && <ErrorNotice error={error} />}

      {data && (
        <Card className="overflow-x-auto">
          {data.data.length === 0 ? (
            <EmptyState message="No users match this search." />
          ) : (
            <table className="min-w-full divide-y divide-gray-200 text-sm">
              <thead className="bg-gray-50 text-left text-xs uppercase tracking-wide text-gray-500">
                <tr>
                  <th className="px-4 py-2 font-medium">Name</th>
                  <th className="px-4 py-2 font-medium">Email</th>
                  <th className="px-4 py-2 font-medium">Roles</th>
                  <th className="px-4 py-2 font-medium">Last login</th>
                  <th className="px-4 py-2 font-medium">Status</th>
                  <th className="px-4 py-2 font-medium">Actions</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-gray-100">
                {data.data.map((user) => (
                  <UserRow
                    key={user.id}
                    user={user}
                    roles={roles}
                    canManage={mayManage(user)}
                    opened={opened === user.id}
                    onToggle={() => setOpened(opened === user.id ? null : user.id)}
                    onGrant={(role) => grant.mutate({ id: user.id, role })}
                    onRevoke={(role) => revoke.mutate({ id: user.id, role })}
                    onSetActive={(active) => setActive.mutate({ id: user.id, active })}
                    onRemove={() => remove.mutate(user.id)}
                    onTemporaryPassword={(password) => {
                      setHandover({ email: user.email, password });
                      window.scrollTo({ top: 0, behavior: 'smooth' });
                    }}
                  />
                ))}
              </tbody>
            </table>
          )}
          <Pagination
            current={data.current}
            totalPages={data.totalPages}
            total={data.total}
            onChange={setCurrent}
          />
        </Card>
      )}

      {failure && (
        <div className="mt-4">
          <ErrorNotice error={failure} />
        </div>
      )}
    </>
  );
}
