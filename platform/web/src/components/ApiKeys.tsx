import { useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';

import { apiClient, type ApiKey } from '../lib/api';
import { formatDate } from '../lib/format';
import { useMe } from '../lib/useMe';
import { Card, EmptyState, ErrorNotice, Spinner } from './ui';

const field = 'rounded-md border border-gray-300 px-3 py-2 text-sm';

/** Credentials for scripts and other systems that use the API. */
export function ApiKeys() {
  const { can } = useMe();
  const [created, setCreated] = useState('');
  const { data, isLoading, error } = useQuery({
    queryKey: ['api-keys'],
    queryFn: () => apiClient.getApiKeys(),
  });

  return (
    <section className="mt-10">
      <h2 className="text-lg font-semibold text-gray-900">API keys</h2>
      <p className="mb-4 mt-1 max-w-3xl text-sm text-gray-500">
        For scripts and other systems: rename devices, keep customers in step, read reports. A key
        acts for the administrator who created it and stops when their account does. It cannot open
        a device, read its password, manage people, or delete a device or customer.
      </p>

      {created && (
        <Card className="mb-6 border-amber-300 bg-amber-50 p-5">
          <h3 className="text-sm font-medium text-amber-900">
            Copy this key now. It is not shown again.
          </h3>
          <code className="mt-2 block break-all rounded bg-white p-3 font-mono text-sm text-gray-900">
            {created}
          </code>
          <button
            type="button"
            onClick={() => setCreated('')}
            className="mt-3 text-sm text-amber-800 hover:underline"
          >
            I have copied it
          </button>
        </Card>
      )}

      {can('administer') && <CreateKey onCreated={setCreated} />}

      {isLoading && <Spinner label="Loading API keys" />}
      {error && <ErrorNotice error={error} />}
      {data && (
        <Card className="overflow-x-auto">
          {data.data.length === 0 ? (
            <EmptyState message="No API keys yet." />
          ) : (
            <table className="min-w-full divide-y divide-gray-200 text-sm">
              <thead className="bg-gray-50 text-left text-xs uppercase tracking-wide text-gray-500">
                <tr>
                  <th className="px-4 py-2 font-medium">Name</th>
                  <th className="px-4 py-2 font-medium">Access</th>
                  <th className="px-4 py-2 font-medium">Acts for</th>
                  <th className="px-4 py-2 font-medium">Last used</th>
                  <th className="px-4 py-2 font-medium">Expires</th>
                  <th className="px-4 py-2 font-medium">Status</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-gray-100">
                {data.data.map((key) => (
                  <KeyRow key={key.id} apiKey={key} canRevoke={can('administer')} />
                ))}
              </tbody>
            </table>
          )}
        </Card>
      )}
    </section>
  );
}

function status(key: ApiKey): string {
  if (key.revoked_at) return 'Revoked';
  if (key.expires_at && new Date(key.expires_at) <= new Date()) return 'Expired';
  return key.working ? 'Working' : 'Stopped: the account it acts for lost its access';
}

function KeyRow({ apiKey, canRevoke }: { apiKey: ApiKey; canRevoke: boolean }) {
  const queryClient = useQueryClient();
  const [confirming, setConfirming] = useState(false);
  const revoke = useMutation({
    mutationFn: () => apiClient.revokeApiKey(apiKey.id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ['api-keys'] }),
  });

  return (
    <tr>
      <td className="px-4 py-2">
        <p className="text-gray-900">{apiKey.name}</p>
        <p className="font-mono text-xs text-gray-500">{apiKey.prefix}…</p>
      </td>
      <td className="px-4 py-2 text-gray-700">{apiKey.can_write ? 'Read and change' : 'Read only'}</td>
      <td className="px-4 py-2 text-gray-700">{apiKey.created_by}</td>
      <td className="px-4 py-2 text-gray-500">
        {apiKey.last_used_at ? formatDate(apiKey.last_used_at) : 'Never'}
        {apiKey.last_used_ip && <p className="text-xs">from {apiKey.last_used_ip}</p>}
      </td>
      <td className="px-4 py-2 text-gray-500">
        {apiKey.expires_at ? formatDate(apiKey.expires_at) : 'Never'}
      </td>
      <td className="px-4 py-2 text-gray-700">
        {status(apiKey)}
        {canRevoke && !apiKey.revoked_at && (
          <button
            type="button"
            disabled={revoke.isPending}
            onClick={() => (confirming ? revoke.mutate() : setConfirming(true))}
            className="ml-3 rounded-md border border-red-300 px-2.5 py-1 text-xs font-medium text-red-700 hover:bg-red-50 disabled:opacity-50"
          >
            {confirming ? `Confirm: stop ${apiKey.name}` : 'Revoke'}
          </button>
        )}
        {revoke.error && <p className="mt-1 text-red-700">{revoke.error.message}</p>}
      </td>
    </tr>
  );
}

function CreateKey({ onCreated }: { onCreated: (key: string) => void }) {
  const queryClient = useQueryClient();
  const create = useMutation({
    mutationFn: (body: Parameters<typeof apiClient.createApiKey>[0]) => apiClient.createApiKey(body),
    onSuccess: ({ key }) => {
      onCreated(key);
      return queryClient.invalidateQueries({ queryKey: ['api-keys'] });
    },
  });

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = event.currentTarget;
    const values = new FormData(form);
    create.mutate(
      {
        name: String(values.get('name')),
        can_write: values.get('access') === 'write',
        // "Never" has no value, and leaving the field out is what means that.
        expires_in_days: Number(values.get('expires')) || undefined,
      },
      { onSuccess: () => form.reset() },
    );
  }

  return (
    <Card className="mb-6 p-5">
      <form onSubmit={submit} className="flex flex-wrap items-end gap-3">
        <label className="text-sm">
          <span className="mb-1 block text-gray-600">What it is for</span>
          <input name="name" required maxLength={100} placeholder="Inventory sync" className={`${field} w-64`} />
        </label>
        <label className="text-sm">
          <span className="mb-1 block text-gray-600">Access</span>
          <select name="access" className={field}>
            <option value="read">Read only</option>
            <option value="write">Read and change</option>
          </select>
        </label>
        <label className="text-sm">
          <span className="mb-1 block text-gray-600">Expires</span>
          <select name="expires" defaultValue="365" className={field}>
            <option value="30">In 30 days</option>
            <option value="90">In 90 days</option>
            <option value="365">In a year</option>
            <option value="">Never</option>
          </select>
        </label>
        <button
          type="submit"
          disabled={create.isPending}
          className="rounded-md bg-indigo-600 px-3 py-2 text-sm font-medium text-white hover:bg-indigo-500 disabled:opacity-50"
        >
          Create key
        </button>
      </form>
      {create.error && <p className="mt-3 text-sm text-red-700">{create.error.message}</p>}
    </Card>
  );
}
