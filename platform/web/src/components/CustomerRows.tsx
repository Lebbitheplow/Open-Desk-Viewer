import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router-dom';

import { apiClient, type Customer } from '../lib/api';
import { formatDate } from '../lib/format';
import { CustomerForm } from './CustomerForm';
import { ErrorNotice, Spinner } from './ui';

const button =
  'whitespace-nowrap rounded-md border border-gray-300 px-2.5 py-1 text-xs font-medium text-gray-700 hover:bg-gray-50';

/** One customer, and what opens beneath: their details or their locations. */
export function CustomerRows({
  customer,
  canEdit,
  onDelete,
}: {
  customer: Customer;
  canEdit: boolean;
  onDelete: () => void;
}) {
  const [panel, setPanel] = useState<'details' | 'locations' | null>(null);
  const queryClient = useQueryClient();

  const update = useMutation({
    mutationFn: (body: Parameters<typeof apiClient.updateCustomer>[1]) =>
      apiClient.updateCustomer(customer.id, body),
    onSuccess: () => {
      setPanel(null);
      void queryClient.invalidateQueries({ queryKey: ['customers'] });
    },
  });

  const toggle = (name: 'details' | 'locations') => setPanel(panel === name ? null : name);
  const contact = [customer.contact_name, customer.contact_phone].filter(Boolean).join(', ');

  return (
    <>
      <tr>
        <td className="px-4 py-2 font-mono text-xs text-gray-700">{customer.code}</td>
        <td className="px-4 py-2 font-medium text-gray-900">{customer.name}</td>
        <td className="px-4 py-2 text-gray-700">
          {contact}
          {customer.contact_email && (
            <div className="text-xs text-gray-500">{customer.contact_email}</div>
          )}
        </td>
        <td className="px-4 py-2 text-gray-700">
          <Link to={`/devices?customer=${customer.id}`} className="text-indigo-600 hover:underline">
            {customer.device_count}
          </Link>
        </td>
        <td className="px-4 py-2 text-gray-500">{formatDate(customer.created_at)}</td>
        <td className="px-4 py-2">
          <div className="flex gap-2">
            <button type="button" onClick={() => toggle('locations')} className={button}>
              {panel === 'locations' ? 'Hide locations' : 'Locations'}
            </button>
            {canEdit && (
              <>
                <button type="button" onClick={() => toggle('details')} className={button}>
                  {panel === 'details' ? 'Cancel' : 'Edit'}
                </button>
                <button
                  type="button"
                  onClick={() => {
                    if (window.confirm(`Delete ${customer.name} and its locations?`)) onDelete();
                  }}
                  className="rounded-md border border-red-300 px-2.5 py-1 text-xs font-medium text-red-700 hover:bg-red-50"
                >
                  Delete
                </button>
              </>
            )}
          </div>
        </td>
      </tr>
      {panel && (
        <tr>
          <td colSpan={6} className="bg-gray-50 px-4 py-4">
            {panel === 'details' ? (
              <CustomerForm
                customer={customer}
                submit="Save"
                pending={update.isPending}
                error={update.error}
                onSubmit={(body) => update.mutate(body)}
              />
            ) : (
              <Locations customerId={customer.id} canEdit={canEdit} />
            )}
          </td>
        </tr>
      )}
    </>
  );
}

function Locations({ customerId, canEdit }: { customerId: string; canEdit: boolean }) {
  const queryClient = useQueryClient();
  const queryKey = ['locations', customerId];
  const refresh = () => queryClient.invalidateQueries({ queryKey });

  const locations = useQuery({
    queryKey,
    queryFn: () => apiClient.getLocations(customerId, 1, 200),
  });
  const create = useMutation({
    mutationFn: (body: { name: string; address?: string }) =>
      apiClient.createLocation(customerId, body),
    onSuccess: refresh,
  });
  const remove = useMutation({
    mutationFn: (id: string) => apiClient.deleteLocation(customerId, id),
    onSuccess: refresh,
  });

  if (locations.isLoading) return <Spinner label="Loading locations" />;
  const error = locations.error ?? create.error ?? remove.error;

  return (
    <div className="space-y-3">
      {locations.data?.data.length === 0 && (
        <p className="text-sm text-gray-500">No locations for this customer.</p>
      )}
      <ul className="space-y-1 text-sm">
        {locations.data?.data.map((location) => (
          <li key={location.id} className="flex items-center gap-3 text-gray-700">
            <span className="font-medium">{location.name}</span>
            <span className="text-gray-500">{location.address}</span>
            {canEdit && (
              <button
                type="button"
                aria-label={`Delete ${location.name}`}
                onClick={() => {
                  if (window.confirm(`Delete ${location.name}? Devices there keep their customer.`)) {
                    remove.mutate(location.id);
                  }
                }}
                className="text-xs text-red-700 hover:underline"
              >
                Delete
              </button>
            )}
          </li>
        ))}
      </ul>
      {canEdit && (
        <form
          className="flex flex-wrap items-end gap-2"
          onSubmit={(event) => {
            event.preventDefault();
            const element = event.currentTarget;
            const form = new FormData(element);
            const name = form.get('name');
            const address = form.get('address');
            if (typeof name !== 'string' || typeof address !== 'string') return;
            create.mutate(
              { name: name.trim(), address: address.trim() || undefined },
              { onSuccess: () => element.reset() },
            );
          }}
        >
          <input
            name="name"
            required
            aria-label="Location name"
            placeholder="Location name"
            className="rounded-md border border-gray-300 px-2 py-1 text-sm"
          />
          <input
            name="address"
            aria-label="Location address"
            placeholder="Address"
            className="w-72 rounded-md border border-gray-300 px-2 py-1 text-sm"
          />
          <button type="submit" disabled={create.isPending} className={button}>
            Add location
          </button>
        </form>
      )}
      {error && <ErrorNotice error={error} />}
    </div>
  );
}
