import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link, useSearchParams } from 'react-router-dom';

import { apiClient } from '../lib/api';
import { formatDate, formatDuration } from '../lib/format';
import { Badge, Card, EmptyState, ErrorNotice, PageHeader, Pagination, Spinner } from '../components/ui';
import { Webhooks } from '../components/Webhooks';

const tabs = [
  ['outages', 'Outages'],
  ['webhooks', 'Webhooks'],
  ['deliveries', 'Deliveries'],
  ['unknown', 'Unknown devices'],
] as const;

const head = 'bg-gray-50 text-left text-xs uppercase tracking-wide text-gray-500';
const field = 'rounded-md border border-gray-300 px-3 py-2 text-sm';

/** Which devices went away, who gets told, and whether they were. */
export default function Alerts() {
  const [params, setParams] = useSearchParams();
  const tab = tabs.find(([key]) => key === params.get('tab'))?.[0] ?? 'outages';

  return (
    <>
      <PageHeader
        title="Alerts"
        description="Devices that dropped offline or lost a permission, and where to send word of it."
      />
      <div className="mb-4 inline-flex rounded-md border border-gray-300 bg-white">
        {tabs.map(([key, label]) => (
          <button
            key={key}
            type="button"
            aria-pressed={tab === key}
            onClick={() => setParams({ tab: key }, { replace: true })}
            className={`px-3 py-2 text-sm font-medium ${
              tab === key ? 'bg-indigo-600 text-white' : 'text-gray-700'
            }`}
          >
            {label}
          </button>
        ))}
      </div>
      {tab === 'outages' && <Outages />}
      {tab === 'webhooks' && <Webhooks />}
      {tab === 'deliveries' && <Deliveries />}
      {tab === 'unknown' && <UnknownDevices />}
    </>
  );
}

function Outages() {
  const [connectivity, setConnectivity] = useState('OFFLINE');
  const [days, setDays] = useState(7);
  const [current, setCurrent] = useState(1);
  const { data, isLoading, error } = useQuery({
    queryKey: ['connectivity-events', connectivity, days, current],
    queryFn: () =>
      apiClient.getConnectivityEvents({
        connectivity: connectivity || undefined,
        since: new Date(Date.now() - days * 24 * 60 * 60 * 1000).toISOString(),
        current,
        pageSize: 25,
      }),
    refetchInterval: 30_000,
  });

  return (
    <>
      <div className="mb-4 flex flex-wrap gap-3">
        <select
          aria-label="Show devices that"
          value={connectivity}
          onChange={(event) => {
            setConnectivity(event.target.value);
            setCurrent(1);
          }}
          className={field}
        >
          <option value="OFFLINE">Went offline</option>
          <option value="STALE">Went quiet</option>
          <option value="ONLINE">Came back</option>
          <option value="">Any change</option>
        </select>
        <select
          aria-label="Period"
          value={days}
          onChange={(event) => {
            setDays(Number(event.target.value));
            setCurrent(1);
          }}
          className={field}
        >
          <option value={1}>Last 24 hours</option>
          <option value={7}>Last 7 days</option>
          <option value={30}>Last 30 days</option>
        </select>
      </div>
      {isLoading && <Spinner label="Loading outages" />}
      {error && <ErrorNotice error={error} />}
      {data && (
        <Card className="overflow-x-auto">
          {data.data.length === 0 ? (
            <EmptyState message="Nothing in this period." />
          ) : (
            <table className="min-w-full divide-y divide-gray-200 text-sm">
              <thead className={head}>
                <tr>
                  <th className="px-4 py-2 font-medium">Device</th>
                  <th className="px-4 py-2 font-medium">When</th>
                  <th className="px-4 py-2 font-medium">Became</th>
                  <th className="px-4 py-2 font-medium">Silent for</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-gray-100">
                {data.data.map((event) => (
                  <tr key={event.id}>
                    <td className="px-4 py-2">
                      <Link
                        to={`/devices/${event.device_id}`}
                        className="font-medium text-indigo-600 hover:underline"
                      >
                        {event.device_name}
                      </Link>
                    </td>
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

function Deliveries() {
  const [state, setState] = useState('');
  const [current, setCurrent] = useState(1);
  const { data, isLoading, error } = useQuery({
    queryKey: ['notification-deliveries', state, current],
    queryFn: () => apiClient.getNotificationDeliveries(state || undefined, current),
    refetchInterval: 10_000,
  });

  return (
    <>
      <select
        aria-label="Filter deliveries"
        value={state}
        onChange={(event) => {
          setState(event.target.value);
          setCurrent(1);
        }}
        className={`mb-4 ${field}`}
      >
        <option value="">All deliveries</option>
        <option value="pending">Waiting</option>
        <option value="delivered">Delivered</option>
        <option value="abandoned">Given up on</option>
      </select>
      {isLoading && <Spinner label="Loading deliveries" />}
      {error && <ErrorNotice error={error} />}
      {data && (
        <Card className="overflow-x-auto">
          {data.data.length === 0 ? (
            <EmptyState message="Nothing has been sent." />
          ) : (
            <table className="min-w-full divide-y divide-gray-200 text-sm">
              <thead className={head}>
                <tr>
                  <th className="px-4 py-2 font-medium">Raised</th>
                  <th className="px-4 py-2 font-medium">Event</th>
                  <th className="px-4 py-2 font-medium">Webhook</th>
                  <th className="px-4 py-2 font-medium">Outcome</th>
                  <th className="px-4 py-2 font-medium">Attempts</th>
                  <th className="px-4 py-2 font-medium">Last error</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-gray-100">
                {data.data.map((delivery) => (
                  <tr key={delivery.id}>
                    <td className="px-4 py-2 text-gray-500">{formatDate(delivery.created_at)}</td>
                    <td className="px-4 py-2 font-mono text-xs text-gray-700">{delivery.event_type}</td>
                    <td className="px-4 py-2 text-gray-700">{delivery.target}</td>
                    <td className="px-4 py-2">
                      <Badge
                        value={
                          delivery.delivered_at ? 'Delivered' : delivery.abandoned_at ? 'Failed' : 'Waiting'
                        }
                      />
                    </td>
                    <td className="px-4 py-2 text-gray-700">{delivery.attempts}</td>
                    <td className="max-w-sm break-words px-4 py-2 text-gray-500">
                      {delivery.last_error ?? '-'}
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

function UnknownDevices() {
  const [current, setCurrent] = useState(1);
  const { data, isLoading, error } = useQuery({
    queryKey: ['device-observations', current],
    queryFn: () => apiClient.getDeviceObservations(current),
  });

  return (
    <>
      <p className="mb-4 text-sm text-gray-500">
        Reporting in without being enrolled, and refused. Usually the app on a device nobody has
        registered yet, or one that was deleted here and still has the app.
      </p>
      {isLoading && <Spinner label="Loading unknown devices" />}
      {error && <ErrorNotice error={error} />}
      {data && (
        <Card className="overflow-x-auto">
          {data.data.length === 0 ? (
            <EmptyState message="No unknown devices have reported in." />
          ) : (
            <table className="min-w-full divide-y divide-gray-200 text-sm">
              <thead className={head}>
                <tr>
                  <th className="px-4 py-2 font-medium">RustDesk ID</th>
                  <th className="px-4 py-2 font-medium">Address</th>
                  <th className="px-4 py-2 font-medium">First seen</th>
                  <th className="px-4 py-2 font-medium">Last seen</th>
                  <th className="px-4 py-2 font-medium">Times</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-gray-100">
                {data.data.map((seen) => (
                  <tr key={seen.rustdesk_id}>
                    <td className="px-4 py-2 font-mono text-gray-900">{seen.rustdesk_id}</td>
                    <td className="px-4 py-2 font-mono text-xs text-gray-700">{seen.client_ip ?? '-'}</td>
                    <td className="px-4 py-2 text-gray-500">{formatDate(seen.first_seen_at)}</td>
                    <td className="px-4 py-2 text-gray-500">{formatDate(seen.last_seen_at)}</td>
                    <td className="px-4 py-2 text-gray-700">{seen.sightings}</td>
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
