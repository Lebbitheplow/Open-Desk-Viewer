import type { FormEvent } from 'react';

import type { Customer, CustomerInput } from '../lib/api';
import { ErrorNotice } from './ui';

const fields: {
  name: keyof CustomerInput;
  label: string;
  type?: string;
  required?: boolean;
  wide?: boolean;
}[] = [
  { name: 'code', label: 'Code', required: true },
  { name: 'name', label: 'Name', required: true },
  { name: 'contact_name', label: 'Contact' },
  { name: 'contact_phone', label: 'Phone', type: 'tel' },
  { name: 'contact_email', label: 'Contact email', type: 'email' },
  { name: 'external_id', label: 'Account number' },
  { name: 'address', label: 'Address', wide: true },
  { name: 'description', label: 'Notes', wide: true },
];

/** The details a technician can later find this customer's devices by. */
export function CustomerForm({
  customer,
  submit,
  pending,
  error,
  onSubmit,
}: {
  customer?: Customer;
  submit: string;
  pending: boolean;
  error: unknown;
  onSubmit: (body: CustomerInput) => void;
}) {
  function handle(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    const text = (name: string) => {
      const value = form.get(name);
      return typeof value === 'string' ? value.trim() : '';
    };
    onSubmit({
      code: text('code'),
      name: text('name'),
      contact_name: text('contact_name'),
      contact_phone: text('contact_phone'),
      contact_email: text('contact_email'),
      external_id: text('external_id'),
      address: text('address'),
      description: text('description'),
    });
  }

  return (
    <form onSubmit={handle}>
      <div className="grid gap-3 sm:grid-cols-2">
        {fields.map((field) => (
          <label key={field.name} className={`text-sm ${field.wide ? 'sm:col-span-2' : ''}`}>
            <span className="mb-1 block text-gray-600">{field.label}</span>
            <input
              name={field.name}
              type={field.type ?? 'text'}
              required={field.required}
              defaultValue={customer?.[field.name] ?? ''}
              autoComplete="off"
              className="w-full rounded-md border border-gray-300 px-3 py-2 text-sm"
            />
          </label>
        ))}
      </div>
      <button
        type="submit"
        disabled={pending}
        className="mt-4 rounded-md bg-indigo-600 px-3 py-2 text-sm font-medium text-white hover:bg-indigo-500 disabled:opacity-50"
      >
        {submit}
      </button>
      {Boolean(error) && (
        <div className="mt-3">
          <ErrorNotice error={error} />
        </div>
      )}
    </form>
  );
}
