import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router-dom';

import { apiClient } from '../lib/api';
import { Card, EmptyState, ErrorNotice, PageHeader, Pagination, Spinner } from '../components/ui';
import { formatDate } from '../lib/format';
import type { LiveSession } from '../lib/types';

/** Everyone connected to a device at this moment. */
export default function Sessions() {
  const [current, setCurrent] = useState(1);
  const queryClient = useQueryClient();

  const { data, isLoading, error } = useQuery({
    queryKey: ['viewer-sessions', current],
    queryFn: () => apiClient.getViewerSessions(current),
    refetchInterval: 5_000,
  });

  const terminate = useMutation({
    mutationFn: (session: LiveSession): Promise<unknown> =>
      session.conn_id === undefined
        ? apiClient.terminateViewerSession(session.id)
        : apiClient.disconnectConnection(session.device_id, session.conn_id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ['viewer-sessions'] }),
  });

  return (
    <>
      <PageHeader
        title="Live sessions"
        description="Everybody connected to a device right now, in a browser or with the RustDesk app. Ending a session takes a few seconds."
      />

      {isLoading && <Spinner label="Loading sessions" />}
      {error && <ErrorNotice error={error} />}
      {terminate.error && (
        <div className="mb-4">
          <ErrorNotice error={terminate.error} />
        </div>
      )}

      {data && (
        <Card className="overflow-x-auto">
          {data.data.length === 0 ? (
            <EmptyState message="Nobody is connected to a device." />
          ) : (
            <table className="min-w-full divide-y divide-gray-200 text-sm">
              <thead className="bg-gray-50 text-left text-xs uppercase tracking-wide text-gray-500">
                <tr>
                  <th className="px-4 py-2 font-medium">Device</th>
                  <th className="px-4 py-2 font-medium">Customer</th>
                  <th className="px-4 py-2 font-medium">Technician</th>
                  <th className="px-4 py-2 font-medium">Started</th>
                  <th className="px-4 py-2 font-medium">From</th>
                  <th className="px-4 py-2 font-medium">Access</th>
                  <th className="px-4 py-2 font-medium">Actions</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-gray-100">
                {data.data.map((session) => (
                  <tr key={session.id}>
                    <td className="px-4 py-2">
                      <Link
                        to={`/devices/${session.device_id}`}
                        className="font-medium text-indigo-600 hover:underline"
                      >
                        {session.device_name}
                      </Link>
                    </td>
                    <td className="px-4 py-2 text-gray-700">{session.customer_name ?? 'None'}</td>
                    <td className="px-4 py-2 text-gray-700">
                      {session.user_name ?? 'Not signed in to the portal'}
                      <div className="text-xs text-gray-500">{session.user_email}</div>
                    </td>
                    <td className="px-4 py-2 text-gray-500">{formatDate(session.started_at)}</td>
                    <td className="px-4 py-2 font-mono text-xs text-gray-500">
                      {session.connected_from ?? 'Unknown'}
                    </td>
                    <td className="px-4 py-2 text-gray-700">
                      {session.conn_id !== undefined
                        ? 'RustDesk app'
                        : session.view_only
                          ? 'View only'
                          : 'Full control'}
                    </td>
                    <td className="px-4 py-2">
                      <button
                        type="button"
                        disabled={session.ending || terminate.isPending}
                        onClick={() => terminate.mutate(session)}
                        className="rounded-md border border-red-300 px-2.5 py-1 text-xs font-medium text-red-700 hover:bg-red-50 disabled:opacity-50"
                      >
                        {session.ending ? 'Ending' : 'End session'}
                      </button>
                    </td>
                  </tr>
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
    </>
  );
}
