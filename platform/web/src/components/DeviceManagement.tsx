import { useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from 'react-router-dom';

import { apiClient, type DeviceDetail } from '../lib/api';
import { Card, ErrorNotice, Spinner } from './ui';

const button =
  'rounded-md border border-gray-300 px-3 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-50';
const danger =
  'rounded-md border border-red-300 px-3 py-2 text-sm font-medium text-red-700 hover:bg-red-50 disabled:opacity-50';
const field = 'w-full rounded-md border border-gray-300 px-3 py-2 text-sm';

/** What an administrator can change about a device. Nothing loads until it is opened. */
export function DeviceManagement({ device }: { device: DeviceDetail }) {
  const [open, setOpen] = useState(false);
  const [outcome, setOutcome] = useState('');
  const queryClient = useQueryClient();
  const navigate = useNavigate();

  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: ['device', device.id] }),
      queryClient.invalidateQueries({ queryKey: ['devices'] }),
    ]);

  const rename = useMutation({
    mutationFn: (name: string) => apiClient.updateDevice(device.id, { name }),
    onSuccess: async () => {
      setOutcome('Renamed.');
      await refresh();
    },
  });
  const setState = useMutation({
    mutationFn: (state: string) => apiClient.updateDevice(device.id, { state }),
    onSuccess: async () => {
      setOutcome('');
      await refresh();
    },
  });
  const disconnect = useMutation({
    mutationFn: () => apiClient.disconnectDevice(device.id),
    onSuccess: (result) =>
      setOutcome(
        `Ended ${result.browser_sessions_ended} in the browser. ${result.queued} from the desktop client will end at the device's next check-in.`,
      ),
  });
  const remove = useMutation({
    mutationFn: () => apiClient.deleteDevice(device.id),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ['devices'] });
      void navigate('/devices');
    },
  });

  const error = rename.error ?? setState.error ?? disconnect.error ?? remove.error;
  const claimed = device.state !== 'DISCOVERED';

  return (
    <Card className="mt-6 p-5">
      <div className="flex items-center justify-between">
        <h2 className="text-base font-medium text-gray-900">Manage this device</h2>
        <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className={button}>
          {open ? 'Close' : 'Manage'}
        </button>
      </div>

      {open && (
        <div className="mt-5 space-y-6">
          <form
            className="flex items-end gap-3"
            onSubmit={(event) => {
              event.preventDefault();
              const name = new FormData(event.currentTarget).get('name');
              if (typeof name === 'string' && name.trim()) rename.mutate(name.trim());
            }}
          >
            <label className="w-80 text-sm">
              <span className="mb-1 block text-gray-600">Name</span>
              <input name="name" required maxLength={255} defaultValue={device.name} className={field} />
            </label>
            <button type="submit" disabled={rename.isPending} className={button}>
              Rename
            </button>
          </form>

          {claimed && <Reassign device={device} onDone={refresh} />}

          <div className="flex flex-wrap gap-3 border-t border-gray-200 pt-5">
            <button
              type="button"
              disabled={disconnect.isPending}
              onClick={() => disconnect.mutate()}
              className={button}
            >
              Disconnect everyone
            </button>
            {claimed && (
              <button
                type="button"
                disabled={setState.isPending}
                onClick={() => setState.mutate(device.state === 'ACTIVE' ? 'DISABLED' : 'ACTIVE')}
                className={button}
              >
                {device.state === 'ACTIVE' ? 'Disable' : 'Enable'}
              </button>
            )}
            <button
              type="button"
              disabled={remove.isPending}
              onClick={() => {
                if (
                  window.confirm(
                    `Delete ${device.name}? It has to be enrolled again to come back. The record of past connections is kept.`,
                  )
                ) {
                  remove.mutate();
                }
              }}
              className={danger}
            >
              Delete
            </button>
          </div>
          <p className="text-sm text-gray-500">
            A disabled device stays on record, but nobody can connect to it through the portal.
          </p>
          {outcome && <p className="text-sm text-green-700">{outcome}</p>}
          {error && <ErrorNotice error={error} />}
        </div>
      )}
    </Card>
  );
}

function Reassign({ device, onDone }: { device: DeviceDetail; onDone: () => Promise<unknown> }) {
  const [customerId, setCustomerId] = useState(device.customer_id ?? '');
  const [groupIds, setGroupIds] = useState(() => device.groups.map((group) => group.id));

  const customers = useQuery({
    queryKey: ['customers', 'all'],
    queryFn: () => apiClient.getCustomers(1, 200),
  });
  const locations = useQuery({
    queryKey: ['locations', customerId],
    queryFn: () => apiClient.getLocations(customerId, 1, 200),
    enabled: Boolean(customerId),
  });
  const groups = useQuery({
    queryKey: ['device-groups', 'all'],
    queryFn: () => apiClient.getDeviceGroups(1, 200),
  });

  const reassign = useMutation({
    mutationFn: (locationId: string) =>
      apiClient.reassignDevice(device.id, {
        customer_id: customerId,
        location_id: locationId || undefined,
        device_group_ids: groupIds,
      }),
    onSuccess: onDone,
  });

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const location = new FormData(event.currentTarget).get('location');
    reassign.mutate(typeof location === 'string' ? location : '');
  }

  const error = customers.error ?? locations.error ?? groups.error ?? reassign.error;
  if (customers.isLoading || groups.isLoading) return <Spinner label="Loading customers and groups" />;

  return (
    <form onSubmit={submit} className="space-y-4 border-t border-gray-200 pt-5">
      <div className="grid gap-4 sm:grid-cols-2">
        <label className="text-sm">
          <span className="mb-1 block text-gray-600">Customer</span>
          <select
            required
            value={customerId}
            onChange={(event) => {
              setCustomerId(event.target.value);
              // The groups decide who can reach the device. Another customer's
              // technicians should not keep it by default.
              setGroupIds(
                event.target.value === device.customer_id ? device.groups.map((group) => group.id) : [],
              );
            }}
            className={field}
          >
            <option value="">Choose a customer</option>
            {customers.data?.data.map((customer) => (
              <option key={customer.id} value={customer.id}>
                {customer.name}
              </option>
            ))}
          </select>
        </label>
        <label className="text-sm">
          <span className="mb-1 block text-gray-600">Location</span>
          <select
            // Remounted once the locations are known, so the current one shows.
            key={`${customerId}-${locations.data ? 'ready' : 'loading'}`}
            name="location"
            defaultValue={customerId === device.customer_id ? device.location_id : ''}
            className={field}
          >
            <option value="">No location</option>
            {locations.data?.data.map((location) => (
              <option key={location.id} value={location.id}>
                {location.name}
              </option>
            ))}
          </select>
        </label>
      </div>

      <fieldset>
        <legend className="mb-1 text-sm text-gray-600">
          Device groups, which decide the technicians who can reach it
        </legend>
        <div className="flex max-h-40 flex-wrap gap-x-5 gap-y-1 overflow-y-auto">
          {groups.data?.data.map((group) => (
            <label key={group.id} className="flex items-center gap-2 text-sm text-gray-700">
              <input
                type="checkbox"
                checked={groupIds.includes(group.id)}
                onChange={(event) =>
                  setGroupIds((ids) =>
                    event.target.checked ? [...ids, group.id] : ids.filter((id) => id !== group.id),
                  )
                }
              />
              {group.name}
            </label>
          ))}
        </div>
      </fieldset>

      <div className="flex items-center gap-3">
        <button type="submit" disabled={reassign.isPending} className={button}>
          Save assignment
        </button>
        {reassign.isSuccess && <span className="text-sm text-green-700">Saved</span>}
      </div>
      {error && <ErrorNotice error={error} />}
    </form>
  );
}
