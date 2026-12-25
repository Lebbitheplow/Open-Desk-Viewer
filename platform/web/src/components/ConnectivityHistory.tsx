import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';

import { apiClient } from '../lib/api';
import { formatDate, formatDuration } from '../lib/format';
import { Badge, Card, EmptyState, ErrorNotice, Pagination, Spinner } from './ui';

/** When the device came and went, for "it keeps dropping out". */
export function ConnectivityHistory({ deviceId }: { deviceId: string }) {
  const [current, setCurrent] = useState(1);
  const { data, isLoading, error } = useQuery({
    queryKey: ['device-connectivity', deviceId, current],
    queryFn: () => apiClient.getDeviceConnectivity(deviceId, current),
  });

  return (
    <Card className="mt-6">
      <div className="border-b border-gray-200 px-4 py-4">
        <h2 className="text-base font-medium text-gray-900">Online history</h2>
      </div>
      {isLoading && <Spinner label="Loading the history" />}
      {error && <ErrorNotice error={error} />}
      {data && data.data.length === 0 && (
        <EmptyState message="This device has not changed state since it was enrolled." />
      )}
      {data && data.data.length > 0 && (
        <>
          <table className="min-w-full divide-y divide-gray-200 text-sm">
            <thead className="bg-gray-50 text-left text-xs uppercase tracking-wide text-gray-500">
              <tr>
                <th className="px-4 py-2 font-medium">When</th>
                <th className="px-4 py-2 font-medium">Became</th>
                <th className="px-4 py-2 font-medium">Silent for</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-gray-100">
              {data.data.map((event) => (
                <tr key={event.id}>
                  <td className="px-4 py-2 text-gray-500">{formatDate(event.occurred_at)}</td>
                  <td className="px-4 py-2">
                    <Badge value={event.connectivity} />
                  </td>
                  <td className="px-4 py-2 text-gray-700">
                    {formatDuration(event.previous_duration_seconds)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          <Pagination
            current={data.current}
            totalPages={data.totalPages}
            total={data.total}
            onChange={setCurrent}
          />
        </>
      )}
    </Card>
  );
}
