import { useEffect, useState } from 'react';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useSearchParams } from 'react-router-dom';
import { apiClient, type Device } from '../lib/api';
import {
  Badge,
  Card,
  EmptyState,
  ErrorNotice,
  PageHeader,
  Pagination,
  Spinner,
} from '../components/ui';
import { ConnectActions } from '../components/ConnectActions';
import { SetupBadge } from '../components/Readiness';
import { formatDate } from '../lib/format';
import { useMe } from '../lib/useMe';

const PAGE_SIZE = 20;
/** Long enough to type a word, short enough not to notice. */
const SEARCH_DELAY = 200;

export default function Devices() {
  // The filters live in the address, so going back from a device returns to the
  // same results and a search can be bookmarked or sent to a colleague.
  const [params, setParams] = useSearchParams();
  const search = params.get('q') ?? '';
  const state = params.get('state') ?? '';
  const connectivity = params.get('connectivity') ?? '';
  const setup = params.get('setup') ?? '';
  const customer = params.get('customer') ?? '';
  const current = Math.max(1, Number(params.get('page')) || 1);

  function setFilter(name: string, value: string) {
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous);
        if (value) next.set(name, value);
        else next.delete(name);
        if (name !== 'page') next.delete('page');
        return next;
      },
      { replace: true },
    );
  }

  const [typed, setTyped] = useState(search);
  useEffect(() => {
    if (typed === search) return;
    const timer = window.setTimeout(() => setFilter('q', typed), SEARCH_DELAY);
    return () => window.clearTimeout(timer);
    // Only typing starts the timer. A change of address is not an edit.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [typed]);

  const { me, can } = useMe();
  const queryClient = useQueryClient();

  const { data, isLoading, error } = useQuery({
    queryKey: ['devices', search, state, connectivity, setup, customer, current],
    queryFn: () =>
      apiClient.getDevices({
        q: search || undefined,
        state: state || undefined,
        connectivity: connectivity || undefined,
        setup: setup || undefined,
        customer: customer || undefined,
        sort: 'online',
        current,
        pageSize: PAGE_SIZE,
      }),
    placeholderData: keepPreviousData,
    // Whether a device is online is the point of the list, so keep it current.
    refetchInterval: 30_000,
  });

  const customers = useQuery({
    queryKey: ['customers', 'all'],
    queryFn: () => apiClient.getCustomers(1, 200),
    // A technician cannot list customers; the filter simply does not appear.
    enabled: Boolean(me?.permissions.view_fleet),
    retry: false,
  });

  const claim = useMutation({
    mutationFn: ({ id, customerId }: { id: string; customerId: string }) =>
      apiClient.claimDevice(id, { customer_id: customerId }),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ['devices'] }),
  });

  return (
    <>
      <PageHeader title="Devices" description="Find a device by its name or by its customer, then connect." />

      <div className="mb-4 flex flex-wrap gap-3">
        <input
          type="search"
          aria-label="Search devices"
          placeholder="Customer, contact, phone, address, device or serial"
          value={typed}
          autoFocus
          onChange={(event) => setTyped(event.target.value)}
          className="w-full rounded-md border border-gray-300 px-3 py-2 text-sm"
        />
        <select
          aria-label="Filter by connectivity"
          value={connectivity}
          onChange={(event) => setFilter('connectivity', event.target.value)}
          className="rounded-md border border-gray-300 px-3 py-2 text-sm"
        >
          <option value="">Online or not</option>
          <option value="ONLINE">Online</option>
          <option value="STALE">Stale</option>
          <option value="OFFLINE">Offline</option>
        </select>
        <select
          aria-label="Filter by state"
          value={state}
          onChange={(event) => setFilter('state', event.target.value)}
          className="rounded-md border border-gray-300 px-3 py-2 text-sm"
        >
          <option value="">Any state</option>
          <option value="DISCOVERED">Discovered</option>
          <option value="ACTIVE">Active</option>
          <option value="DISABLED">Disabled</option>
          <option value="DECOMMISSIONED">Decommissioned</option>
        </select>
        <select
          aria-label="Filter by setup"
          value={setup}
          onChange={(event) => setFilter('setup', event.target.value)}
          className="rounded-md border border-gray-300 px-3 py-2 text-sm"
        >
          <option value="">Any setup</option>
          <option value="ready">Ready for unattended access</option>
          <option value="incomplete">Setup incomplete</option>
        </select>
        {customers.data && (
          <select
            aria-label="Filter by customer"
            value={customer}
            onChange={(event) => setFilter('customer', event.target.value)}
            className="rounded-md border border-gray-300 px-3 py-2 text-sm"
          >
            <option value="">Any customer</option>
            {customers.data.data.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </select>
        )}
      </div>

      {isLoading && <Spinner label="Loading devices" />}
      {error && <ErrorNotice error={error} />}
      {claim.error && <ErrorNotice error={claim.error} />}

      {data && (
        <Card className="overflow-x-auto">
          {data.data.length === 0 ? (
            <EmptyState message="No devices match these filters." />
          ) : (
            <table className="min-w-full divide-y divide-gray-200 text-sm">
              <thead className="bg-gray-50 text-left text-xs uppercase tracking-wide text-gray-500">
                <tr>
                  <th className="px-4 py-2 font-medium">Name</th>
                  <th className="px-4 py-2 font-medium">Serial</th>
                  <th className="px-4 py-2 font-medium">Customer</th>
                  <th className="px-4 py-2 font-medium">State</th>
                  <th className="px-4 py-2 font-medium">Connectivity</th>
                  <th className="px-4 py-2 font-medium">Last seen</th>
                  <th className="px-4 py-2 font-medium">Actions</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-gray-100">
                {data.data.map((device) => (
                  <DeviceRow
                    key={device.id}
                    device={device}
                    canClaim={Boolean(customers.data) && can('administer')}
                    onClaim={(customerId) => claim.mutate({ id: device.id, customerId })}
                    canConnect={can('connect')}
                  />
                ))}
              </tbody>
            </table>
          )}
          <Pagination
            current={data.current}
            totalPages={data.totalPages}
            total={data.total}
            onChange={(page) => setFilter('page', String(page))}
          />
        </Card>
      )}
    </>
  );
}

function DeviceRow({
  device,
  canClaim,
  canConnect,
  onClaim,
}: {
  device: Device;
  canClaim: boolean;
  canConnect: boolean;
  onClaim: (customerId: string) => void;
}) {
  const [claiming, setClaiming] = useState(false);
  const customers = useQuery({
    queryKey: ['customers', 'all'],
    queryFn: () => apiClient.getCustomers(1, 200),
    enabled: claiming,
    retry: false,
  });

  return (
    <tr>
      <td className="px-4 py-2">
        <Link to={`/devices/${device.id}`} className="font-medium text-indigo-600 hover:underline">
          {device.name}
        </Link>
        <div className="text-xs text-gray-500">{device.hostname ?? device.rustdesk_id}</div>
      </td>
      <td className="px-4 py-2 font-mono text-xs text-gray-700">
        {device.serial_number ?? '-'}
      </td>
      <td className="px-4 py-2 text-gray-700">
        {device.customer_name ?? 'No customer'}
        <CustomerContact device={device} />
      </td>
      <td className="px-4 py-2">
        <Badge value={device.state} />
      </td>
      <td className="px-4 py-2">
        <Badge value={device.connectivity} />
        <SetupBadge readiness={device.readiness} />
      </td>
      <td className="px-4 py-2 text-gray-500">{formatDate(device.last_seen_at)}</td>
      <td className="px-4 py-2">
        <div className="flex items-center gap-2">
          {device.state === 'DISCOVERED' && canClaim && !claiming && (
            <button
              type="button"
              onClick={() => setClaiming(true)}
              className="rounded-md bg-indigo-600 px-2.5 py-1 text-xs font-medium text-white hover:bg-indigo-500"
            >
              Claim
            </button>
          )}
          {claiming && (
            <select
              aria-label={`Claim ${device.name} for customer`}
              defaultValue=""
              onChange={(event) => {
                if (event.target.value) {
                  onClaim(event.target.value);
                  setClaiming(false);
                }
              }}
              className="rounded-md border border-gray-300 px-2 py-1 text-xs"
            >
              <option value="">Choose customer…</option>
              {customers.data?.data.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          )}
          {device.state === 'ACTIVE' && canConnect && <ConnectActions device={device} />}
        </div>
      </td>
    </tr>
  );
}

/** What the technician has in front of them when the customer calls. */
function CustomerContact({ device }: { device: Device }) {
  const lines = [
    [device.contact_name, device.contact_phone].filter(Boolean).join(', '),
    device.contact_email,
    [device.location_name, device.location_address ?? device.customer_address].filter(Boolean).join(', '),
  ].filter(Boolean);
  if (lines.length === 0) return null;
  return (
    <div className="text-xs text-gray-500">
      {lines.map((line) => (
        <div key={line}>{line}</div>
      ))}
    </div>
  );
}
