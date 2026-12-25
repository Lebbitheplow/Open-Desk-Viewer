import { useMutation } from '@tanstack/react-query';

import { apiClient, type Device } from '../lib/api';

/**
 * ConnectActions opens the device's screen.
 *
 * In a tab of its own, so the search stays where it was and several devices can
 * be open side by side. The desktop client remains for what a browser cannot
 * do, such as moving files.
 */
export function ConnectActions({ device, detailed = false }: { device: Device; detailed?: boolean }) {
  const desktop = useMutation({
    mutationFn: () => apiClient.connectDevice(device.id),
    onSuccess: (result) => {
      window.location.href = result.uri;
    },
  });

  const size = detailed ? 'px-3 py-2 text-sm' : 'px-2.5 py-1 text-xs';
  const secondary = `whitespace-nowrap rounded-md border border-gray-300 font-medium text-gray-700 hover:bg-gray-50 ${size}`;
  // Still offered when the device looks offline: it may have come back since
  // its last check-in, and the attempt says for certain.
  const primary =
    device.connectivity === 'ONLINE'
      ? 'bg-indigo-600 text-white hover:bg-indigo-500'
      : 'border border-gray-300 text-gray-500 hover:bg-gray-50';

  return (
    <div className="flex items-center gap-2">
      <a
        href={`/connect/${device.id}`}
        target="_blank"
        rel="noopener"
        aria-label={`Connect to ${device.name}`}
        className={`rounded-md font-medium ${size} ${primary}`}
      >
        Connect
      </a>
      <a
        href={`/connect/${device.id}?view=1`}
        target="_blank"
        rel="noopener"
        aria-label={`View ${device.name} without control`}
        className={secondary}
      >
        View only
      </a>
      {detailed && (
        <button
          type="button"
          onClick={() => desktop.mutate()}
          disabled={desktop.isPending}
          className={secondary}
        >
          Open in the desktop app
        </button>
      )}
      {desktop.error && (
        <span role="alert" className="text-sm text-red-700">
          {desktop.error.message}
        </span>
      )}
    </div>
  );
}
