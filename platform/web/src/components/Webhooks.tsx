import { useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';

import { apiClient, type NotificationTarget } from '../lib/api';
import { formatDate } from '../lib/format';
import { useMe } from '../lib/useMe';
import { Card, EmptyState, ErrorNotice, Spinner } from './ui';

const button =
  'rounded-md border border-gray-300 px-2.5 py-1 text-xs font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-50';
const field = 'w-full rounded-md border border-gray-300 px-3 py-2 text-sm';

const eventNames: Record<string, string> = {
  'device.offline': 'A device goes offline',
  'device.stale': 'A device goes quiet',
  'device.online': 'A device comes back',
  'device.not_ready': 'A device loses a permission it needs',
};

/** Where alerts are sent. A chat tool, a ticket system, or anything that takes a webhook. */
export function Webhooks() {
  const { can } = useMe();
  const { data, isLoading, error } = useQuery({
    queryKey: ['notification-targets'],
    queryFn: () => apiClient.getNotificationTargets(),
    refetchInterval: 10_000,
  });

  if (isLoading) return <Spinner label="Loading webhooks" />;
  if (error) return <ErrorNotice error={error} />;
  if (!data) return null;

  return (
    <div className="space-y-6">
      <Card>
        {data.data.length === 0 ? (
          <EmptyState message="No alerts are being sent anywhere yet." />
        ) : (
          <ul className="divide-y divide-gray-100">
            {data.data.map((target) => (
              <Webhook key={target.id} target={target} canEdit={can('administer')} />
            ))}
          </ul>
        )}
      </Card>
      {can('administer') && <AddWebhook />}
    </div>
  );
}

function Webhook({ target, canEdit }: { target: NotificationTarget; canEdit: boolean }) {
  const queryClient = useQueryClient();
  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: ['notification-targets'] }),
      queryClient.invalidateQueries({ queryKey: ['notification-deliveries'] }),
    ]);
  const pause = useMutation({
    mutationFn: () => apiClient.updateNotificationTarget(target.id, { enabled: !target.enabled }),
    onSuccess: refresh,
  });
  const test = useMutation({
    mutationFn: () => apiClient.testNotificationTarget(target.id),
    onSuccess: refresh,
  });
  const remove = useMutation({
    mutationFn: () => apiClient.deleteNotificationTarget(target.id),
    onSuccess: refresh,
  });
  const error = pause.error ?? test.error ?? remove.error;

  return (
    <li className="px-5 py-4 text-sm">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0">
          <p className="font-medium text-gray-900">
            {target.name}
            {!target.enabled && <span className="ml-2 font-normal text-gray-500">Paused</span>}
          </p>
          <p className="break-all text-gray-500">{target.url}</p>
          <p className="mt-1 text-gray-700">
            {target.event_types.length === 0
              ? 'Every event'
              : target.event_types.map((event) => eventNames[event] ?? event).join(', ')}
            . {target.has_secret ? 'Signed.' : 'Not signed.'}
          </p>
          {target.consecutive_failures > 0 ? (
            <p className="mt-1 text-red-700">
              Failing since {target.last_success_at ? formatDate(target.last_success_at) : 'it was added'}:{' '}
              {target.last_failure_reason}
            </p>
          ) : (
            <p className="mt-1 text-gray-500">
              {target.last_success_at
                ? `Last delivered ${formatDate(target.last_success_at)}`
                : 'Nothing delivered yet'}
            </p>
          )}
          {test.isSuccess && (
            <p className="mt-1 text-green-700">
              Test queued. Deliveries shows whether it arrived, usually within 15 seconds.
            </p>
          )}
        </div>
        {canEdit && (
          <div className="flex shrink-0 gap-2">
            <button type="button" disabled={test.isPending} onClick={() => test.mutate()} className={button}>
              Send a test
            </button>
            <button type="button" disabled={pause.isPending} onClick={() => pause.mutate()} className={button}>
              {target.enabled ? 'Pause' : 'Resume'}
            </button>
            <button
              type="button"
              disabled={remove.isPending}
              onClick={() => {
                if (window.confirm(`Stop sending alerts to ${target.name}? Its delivery record goes too.`)) {
                  remove.mutate();
                }
              }}
              className="rounded-md border border-red-300 px-2.5 py-1 text-xs font-medium text-red-700 hover:bg-red-50 disabled:opacity-50"
            >
              Remove
            </button>
          </div>
        )}
      </div>
      {error && <ErrorNotice error={error} />}
    </li>
  );
}

function AddWebhook() {
  const queryClient = useQueryClient();
  const [formKey, setFormKey] = useState(0);
  const settings = useQuery({ queryKey: ['settings'], queryFn: () => apiClient.getSettings() });
  const create = useMutation({
    mutationFn: apiClient.createNotificationTarget,
    onSuccess: async () => {
      setFormKey((key) => key + 1);
      await queryClient.invalidateQueries({ queryKey: ['notification-targets'] });
    },
  });

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    const text = (name: string) => {
      const value = form.get(name);
      return typeof value === 'string' ? value.trim() : '';
    };
    create.mutate({
      name: text('name'),
      url: text('url'),
      secret: text('secret') || undefined,
      event_types: form.getAll('event').filter((value) => typeof value === 'string'),
    });
  }

  return (
    <Card className="p-5">
      <h2 className="text-base font-medium text-gray-900">Add a webhook</h2>
      <form key={formKey} onSubmit={submit} className="mt-4 space-y-4">
        <div className="grid gap-4 sm:grid-cols-3">
          <label className="text-sm">
            <span className="mb-1 block text-gray-600">Name</span>
            <input name="name" required maxLength={255} className={field} />
          </label>
          <label className="text-sm">
            <span className="mb-1 block text-gray-600">Address</span>
            <input
              name="url"
              type="url"
              required
              pattern="https://.+"
              title="An address that begins with https://"
              placeholder="https://"
              className={field}
            />
          </label>
          <label className="text-sm">
            <span className="mb-1 block text-gray-600">Signing secret, optional</span>
            <input name="secret" type="password" autoComplete="new-password" className={field} />
          </label>
        </div>
        <fieldset>
          <legend className="mb-1 text-sm text-gray-600">Send when. Choose none for everything.</legend>
          <div className="flex flex-wrap gap-x-5 gap-y-1">
            {settings.data?.notification_events.map((event) => (
              <label key={event} className="flex items-center gap-2 text-sm text-gray-700">
                <input type="checkbox" name="event" value={event} />
                {eventNames[event] ?? event}
              </label>
            ))}
          </div>
        </fieldset>
        <button
          type="submit"
          disabled={create.isPending}
          className="rounded-md bg-indigo-600 px-3 py-2 text-sm font-medium text-white hover:bg-indigo-500 disabled:opacity-50"
        >
          Add webhook
        </button>
        {create.error && <ErrorNotice error={create.error} />}
      </form>
    </Card>
  );
}
