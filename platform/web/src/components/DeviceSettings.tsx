import { useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';

import { apiClient, type DeviceStrategy } from '../lib/api';
import { Card, ErrorNotice, Spinner } from './ui';

/**
 * The policies worth offering. The API accepts a few more, about how the device
 * checks passwords; changing those from here would stop the managed password
 * working, so they are left alone and kept as they are.
 */
const policies: [key: string, label: string][] = [
  ['enable-keyboard', 'Control the device'],
  ['enable-clipboard', 'Share the clipboard'],
  ['enable-file-transfer', 'Transfer files'],
  ['enable-audio', 'Hear the device'],
  ['enable-record-session', 'Record sessions'],
  ['enable-remote-restart', 'Restart the device'],
  ['enable-block-input', "Block the user's own input"],
  ['enable-tunnel', 'Tunnel network ports'],
  ['allow-remote-config-modification', 'Change its settings remotely'],
];

/** What a connection to this device may do. Nothing loads until it is opened. */
export function DeviceSettings({ deviceId }: { deviceId: string }) {
  const [open, setOpen] = useState(false);
  const { data, error } = useQuery({
    queryKey: ['device-strategy', deviceId],
    queryFn: () => apiClient.getDeviceStrategy(deviceId),
    enabled: open,
  });

  return (
    <Card className="mt-6 p-5">
      <div className="flex items-center justify-between">
        <h2 className="text-base font-medium text-gray-900">What a connection may do</h2>
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen(!open)}
          className="rounded-md border border-gray-300 px-3 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50"
        >
          {open ? 'Close' : 'Change'}
        </button>
      </div>
      {open && error && <ErrorNotice error={error} />}
      {open && !data && !error && <Spinner label="Loading the settings" />}
      {open && data && <Policies deviceId={deviceId} strategy={data} />}
    </Card>
  );
}

function Policies({ deviceId, strategy }: { deviceId: string; strategy: DeviceStrategy }) {
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (options: Record<string, string>) => apiClient.setDeviceStrategy(deviceId, options),
    onSuccess: (saved) => queryClient.setQueryData(['device-strategy', deviceId], saved),
  });

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    const options = { ...strategy.config_options };
    for (const [key] of policies) {
      const value = form.get(key);
      const chosen = typeof value === 'string' ? value : '';
      // A key that was set and is now left to the device is sent as empty: the
      // device clears only what it is told to clear.
      if (chosen || key in options) options[key] = chosen;
    }
    save.mutate(options);
  }

  return (
    <form onSubmit={submit} className="mt-5 space-y-4">
      <div className="grid gap-4 sm:grid-cols-2">
        {policies.map(([key, label]) => (
          <label key={key} className="flex items-center justify-between gap-4 text-sm text-gray-700">
            {label}
            <select
              name={key}
              defaultValue={strategy.config_options[key] ?? ''}
              className="rounded-md border border-gray-300 px-2 py-1.5 text-sm"
            >
              <option value="">Leave to the device</option>
              <option value="Y">Allow</option>
              <option value="N">Do not allow</option>
            </select>
          </label>
        ))}
      </div>
      <div className="flex items-center gap-3">
        <button
          type="submit"
          disabled={save.isPending}
          className="rounded-md bg-indigo-600 px-3 py-2 text-sm font-medium text-white hover:bg-indigo-500 disabled:opacity-50"
        >
          Save
        </button>
        {save.isSuccess && (
          <span className="text-sm text-green-700">
            Saved. The device picks this up when it next checks in.
          </span>
        )}
      </div>
      {save.error && <ErrorNotice error={save.error} />}
    </form>
  );
}
