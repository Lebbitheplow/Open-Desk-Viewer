import { useState, type FormEvent, type ReactNode } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ApiError, apiClient, type DeviceClaim } from '../lib/api';
import { Card, ErrorNotice, PageHeader, Spinner } from '../components/ui';
import { formatDate } from '../lib/format';

/**
 * Registration by link. The person at a new device sees a code and a link; an
 * administrator follows the link (or types the code at /claim), checks that
 * the device described is the one they expect, and chooses where it belongs.
 * Approving here is what lets the device enrol itself on its next poll.
 */
export default function ClaimDevice() {
  const { code } = useParams();
  return code ? <ReviewClaim code={code} /> : <EnterCode />;
}

function EnterCode() {
  const navigate = useNavigate();
  const [value, setValue] = useState('');

  const submit = (event: FormEvent) => {
    event.preventDefault();
    const code = value.trim().toUpperCase();
    if (code) void navigate(`/claim/${encodeURIComponent(code)}`);
  };

  return (
    <>
      <PageHeader
        title="Register a device"
        description="Enter the code shown on the device. It is valid for ten minutes."
      />
      <Card className="max-w-md p-5">
        <form onSubmit={submit} className="flex items-end gap-3">
          <label className="flex-1 text-sm">
            <span className="mb-1 block text-gray-600">Registration code</span>
            <input
              name="code"
              value={value}
              onChange={(event) => setValue(event.target.value)}
              placeholder="ABCD-EFGH"
              autoComplete="off"
              className="w-full rounded-md border border-gray-300 px-3 py-2 font-mono text-sm uppercase tracking-widest"
            />
          </label>
          <button
            type="submit"
            disabled={!value.trim()}
            className="rounded-md bg-indigo-600 px-3 py-2 text-sm font-medium text-white hover:bg-indigo-500 disabled:opacity-50"
          >
            Continue
          </button>
        </form>
      </Card>
      <SetupSteps />
    </>
  );
}

/** What to tell the person holding a device that does not have the app yet. */
function SetupSteps() {
  const { data } = useQuery({ queryKey: ['settings'], queryFn: () => apiClient.getSettings() });
  const download = data?.client_download_url;

  return (
    <Card className="mt-6 max-w-xl p-5">
      <h2 className="text-base font-medium text-gray-900">On an Android device</h2>
      <ol className="mt-3 list-decimal space-y-2 pl-5 text-sm text-gray-700">
        <li>
          {download ? (
            <>
              Install the app from{' '}
              <a href={download} className="break-all text-indigo-600 underline">
                {download}
              </a>
            </>
          ) : (
            'Install the app your administrator supplies.'
          )}
        </li>
        <li>Open it. A registration code appears; enter it above.</li>
        <li>
          Follow the list under Set up this device in the app until every line is ticked. That is
          done once.
        </li>
      </ol>
      <p className="mt-3 text-sm text-gray-500">
        The device then appears under Devices. Setup incomplete next to it means a line was missed.
      </p>
    </Card>
  );
}

function ReviewClaim({ code }: { code: string }) {
  const claim = useQuery({
    queryKey: ['device-claim', code],
    queryFn: () => apiClient.getDeviceClaim(code),
  });

  if (claim.isLoading) return <Spinner label="Looking up the device" />;

  if (claim.error instanceof ApiError && claim.error.status === 404) {
    return (
      <>
        <PageHeader title="Register a device" />
        <Card className="max-w-xl p-5">
          <p className="text-sm text-gray-700">
            No device is waiting with the code <span className="font-mono">{code}</span>. Check it
            against the device, or ask for a fresh code: the app starts a new one when the old one
            expires.
          </p>
          <Link to="/claim" className="mt-3 inline-block text-sm text-indigo-600 hover:underline">
            Enter a different code
          </Link>
        </Card>
      </>
    );
  }
  if (claim.error) return <ErrorNotice error={claim.error} />;
  if (!claim.data) return null;

  return (
    <>
      <PageHeader
        title="Register a device"
        description="Check this is the device in front of the customer before approving it."
      />
      <DeviceSummary claim={claim.data} />
      <Outcome claim={claim.data} />
    </>
  );
}

function DeviceSummary({ claim }: { claim: DeviceClaim }) {
  const rows: [string, string][] = [
    ['Code', claim.code],
    ['Device', claim.hostname || 'not reported'],
    ['Operating system', claim.os || 'not reported'],
    ['Serial', claim.serial || 'not reported'],
    ['RustDesk ID', claim.rustdesk_id || 'not reported'],
    ['Requested from', claim.client_ip || 'unknown'],
    ['Requested', formatDate(claim.created_at)],
    ['Code expires', formatDate(claim.expires_at)],
  ];
  return (
    <Card className="mb-6 max-w-xl">
      <dl className="divide-y divide-gray-100 text-sm">
        {rows.map(([label, value]) => (
          <div key={label} className="grid grid-cols-3 gap-4 px-5 py-2.5">
            <dt className="text-gray-500">{label}</dt>
            <dd className="col-span-2 break-all font-medium text-gray-900">{value}</dd>
          </div>
        ))}
      </dl>
    </Card>
  );
}

function Outcome({ claim }: { claim: DeviceClaim }) {
  switch (claim.status) {
    case 'pending':
      return <ApproveForm code={claim.code} />;
    case 'approved':
    case 'consumed':
      return (
        <Notice tone="green" title="Approved">
          The device enrols itself within a few seconds and then appears under{' '}
          <Link to="/devices" className="underline">
            Devices
          </Link>
          , named by its serial.
        </Notice>
      );
    case 'denied':
      return (
        <Notice tone="red" title="Refused">
          This device was refused. It will not be enrolled with this code.
        </Notice>
      );
    default:
      return (
        <Notice tone="amber" title="This code has expired">
          Ask the person at the device to keep the app open: it shows a new code automatically,
          and you can approve that one instead.
        </Notice>
      );
  }
}

function ApproveForm({ code }: { code: string }) {
  const queryClient = useQueryClient();
  const [customerId, setCustomerId] = useState('');
  const [locationId, setLocationId] = useState('');
  const [groupId, setGroupId] = useState('');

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

  const done = () => queryClient.invalidateQueries({ queryKey: ['device-claim', code] });
  const approve = useMutation({
    mutationFn: () =>
      apiClient.approveDeviceClaim(code, {
        customer_id: customerId,
        location_id: locationId || undefined,
        device_group_id: groupId || undefined,
      }),
    onSuccess: done,
  });
  const deny = useMutation({ mutationFn: () => apiClient.denyDeviceClaim(code), onSuccess: done });
  const busy = approve.isPending || deny.isPending;

  return (
    <Card className="max-w-xl p-5">
      <form
        onSubmit={(event) => {
          event.preventDefault();
          if (customerId) approve.mutate();
        }}
        className="space-y-4"
      >
        <Select
          label="Customer"
          required
          value={customerId}
          onChange={(value) => {
            setCustomerId(value);
            setLocationId('');
          }}
          options={customers.data?.data.map((c) => ({ value: c.id, label: c.name })) ?? []}
        />
        <Select
          label="Location (optional)"
          value={locationId}
          onChange={setLocationId}
          disabled={!customerId}
          options={locations.data?.data.map((l) => ({ value: l.id, label: l.name })) ?? []}
        />
        <Select
          label="Device group (optional)"
          value={groupId}
          onChange={setGroupId}
          options={groups.data?.data.map((g) => ({ value: g.id, label: g.name })) ?? []}
        />
        <div className="flex gap-3 pt-1">
          <button
            type="submit"
            disabled={!customerId || busy}
            className="rounded-md bg-indigo-600 px-3 py-2 text-sm font-medium text-white hover:bg-indigo-500 disabled:opacity-50"
          >
            Approve and enrol
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={() => deny.mutate()}
            className="rounded-md border border-red-300 px-3 py-2 text-sm font-medium text-red-700 hover:bg-red-50 disabled:opacity-50"
          >
            Refuse
          </button>
        </div>
      </form>
      {(approve.error || deny.error) && (
        <div className="mt-4">
          <ErrorNotice error={approve.error ?? deny.error} />
        </div>
      )}
    </Card>
  );
}

function Select({
  label,
  value,
  onChange,
  options,
  required = false,
  disabled = false,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  options: { value: string; label: string }[];
  required?: boolean;
  disabled?: boolean;
}) {
  return (
    <label className="block text-sm">
      <span className="mb-1 block text-gray-600">{label}</span>
      <select
        value={value}
        required={required}
        disabled={disabled}
        onChange={(event) => onChange(event.target.value)}
        className="w-full rounded-md border border-gray-300 px-3 py-2 text-sm disabled:bg-gray-50"
      >
        <option value="">{required ? 'Choose…' : 'None'}</option>
        {options.map((option) => (
          <option key={option.value} value={option.value}>
            {option.label}
          </option>
        ))}
      </select>
    </label>
  );
}

function Notice({
  tone,
  title,
  children,
}: {
  tone: 'green' | 'red' | 'amber';
  title: string;
  children: ReactNode;
}) {
  const styles = {
    green: 'border-green-200 bg-green-50 text-green-900',
    red: 'border-red-200 bg-red-50 text-red-900',
    amber: 'border-amber-200 bg-amber-50 text-amber-900',
  }[tone];
  return (
    <div role="status" className={`max-w-xl rounded-md border p-4 text-sm ${styles}`}>
      <h2 className="font-medium">{title}</h2>
      <p className="mt-1">{children}</p>
    </div>
  );
}
