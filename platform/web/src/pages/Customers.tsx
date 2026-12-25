import { useState } from 'react';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { apiClient, type CustomerInput } from '../lib/api';
import { CustomerForm } from '../components/CustomerForm';
import { CustomerRows } from '../components/CustomerRows';
import {
  Card,
  EmptyState,
  ErrorNotice,
  PageHeader,
  Pagination,
  Spinner,
} from '../components/ui';
import { useMe } from '../lib/useMe';

export default function Customers() {
  const [current, setCurrent] = useState(1);
  const [creating, setCreating] = useState(false);
  const [search, setSearch] = useState('');
  const { can } = useMe();

  const queryClient = useQueryClient();

  const { data, isLoading, error } = useQuery({
    queryKey: ['customers', search, current],
    queryFn: () => apiClient.getCustomers(current, 20, search || undefined),
    placeholderData: keepPreviousData,
  });

  const create = useMutation({
    mutationFn: (body: CustomerInput) => apiClient.createCustomer(body),
    onSuccess: () => {
      setCreating(false);
      void queryClient.invalidateQueries({ queryKey: ['customers'] });
    },
  });

  const remove = useMutation({
    mutationFn: (id: string) => apiClient.deleteCustomer(id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ['customers'] }),
  });

  return (
    <>
      <PageHeader
        title="Customers"
        description="Organisations whose devices this deployment manages."
        action={
          can('administer') && (
            <button
              type="button"
              onClick={() => setCreating((v) => !v)}
              className="rounded-md bg-indigo-600 px-3 py-2 text-sm font-medium text-white hover:bg-indigo-500"
            >
              {creating ? 'Cancel' : 'New customer'}
            </button>
          )
        }
      />

      {creating && (
        <Card className="mb-6 p-5">
          <CustomerForm
            submit="Create"
            pending={create.isPending}
            error={create.error}
            onSubmit={(body) => create.mutate(body)}
          />
        </Card>
      )}

      <input
        type="search"
        aria-label="Search customers"
        placeholder="Search by name, code, contact, phone or address"
        value={search}
        onChange={(event) => {
          setSearch(event.target.value);
          setCurrent(1);
        }}
        className="mb-4 w-96 rounded-md border border-gray-300 px-3 py-2 text-sm"
      />

      {isLoading && <Spinner label="Loading customers" />}
      {error && <ErrorNotice error={error} />}
      {remove.error && (
        <div className="mb-4">
          <ErrorNotice error={remove.error} />
        </div>
      )}

      {data && (
        <Card className="overflow-x-auto">
          {data.data.length === 0 ? (
            <EmptyState message={search ? 'No customers match this search.' : 'No customers yet.'} />
          ) : (
            <table className="min-w-full divide-y divide-gray-200 text-sm">
              <thead className="bg-gray-50 text-left text-xs uppercase tracking-wide text-gray-500">
                <tr>
                  <th className="px-4 py-2 font-medium">Code</th>
                  <th className="px-4 py-2 font-medium">Name</th>
                  <th className="px-4 py-2 font-medium">Contact</th>
                  <th className="px-4 py-2 font-medium">Devices</th>
                  <th className="px-4 py-2 font-medium">Created</th>
                  <th className="px-4 py-2 font-medium">Actions</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-gray-100">
                {data.data.map((customer) => (
                  <CustomerRows
                    key={customer.id}
                    customer={customer}
                    canEdit={can('administer')}
                    onDelete={() => remove.mutate(customer.id)}
                  />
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
