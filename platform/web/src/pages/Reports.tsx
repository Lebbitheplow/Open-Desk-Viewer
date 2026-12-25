import { useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';

import { apiClient, type ReportName } from '../lib/api';
import { Card, EmptyState, ErrorNotice, PageHeader, Spinner } from '../components/ui';
import { formatDate } from '../lib/format';

const PREVIEW_ROWS = 50;

const reports: { name: ReportName; title: string; description: string; dated?: boolean }[] = [
  {
    name: 'device-inventory',
    title: 'Device inventory',
    description: 'Every device, whose it is, and whether it is enrolled and online.',
  },
  {
    name: 'session-history',
    title: 'Session history',
    description: 'Who connected to what, when, for how long, and what they noted.',
    dated: true,
  },
  {
    name: 'access-review',
    title: 'Access review',
    description: 'Which devices each technician can reach, and through which groups.',
  },
];

/** A day in the reader's own time zone, as the instant the API takes. */
function startOfDay(day: string, addDays = 0): string | undefined {
  if (!day) return undefined;
  const date = new Date(`${day}T00:00:00`);
  date.setDate(date.getDate() + addDays);
  return date.toISOString();
}

export default function Reports() {
  const [name, setName] = useState<ReportName>('device-inventory');
  const [from, setFrom] = useState('');
  const [to, setTo] = useState('');
  const chosen = reports.find((report) => report.name === name) ?? reports[0];
  // "To" includes the day it names, which is what a person choosing it means.
  const range = chosen.dated ? { from: startOfDay(from), to: startOfDay(to, 1) } : {};

  // Asked for, never loaded with the page: each run is recorded in the audit log.
  const preview = useMutation({ mutationFn: () => apiClient.getReport(name, range) });
  const download = useMutation({
    mutationFn: () => apiClient.downloadReport(name, range),
    onSuccess: (file) => {
      const link = document.createElement('a');
      link.href = URL.createObjectURL(file);
      link.download = `odv-${name}-${new Date().toISOString().slice(0, 10)}.csv`;
      link.click();
      URL.revokeObjectURL(link.href);
    },
  });

  const settings = useQuery({ queryKey: ['settings'], queryFn: () => apiClient.getSettings() });
  const statistics = useMutation({
    mutationFn: () => apiClient.openStatistics(),
    onSuccess: ({ url }) => window.location.assign(url),
  });

  function choose(next: ReportName) {
    setName(next);
    preview.reset();
    download.reset();
  }

  const report = preview.data;
  const error = preview.error ?? download.error ?? statistics.error;

  return (
    <>
      <PageHeader
        title="Reports"
        description="Running a report is recorded in the audit log."
        action={
          settings.data?.statistics && (
            <button
              type="button"
              disabled={statistics.isPending}
              onClick={() => statistics.mutate()}
              className="rounded-md bg-indigo-600 px-3 py-2 text-sm font-medium text-white hover:bg-indigo-500 disabled:opacity-50"
            >
              Open statistics
            </button>
          )
        }
      />

      <div className="grid gap-4 sm:grid-cols-3">
        {reports.map((option) => (
          <button
            key={option.name}
            type="button"
            aria-pressed={option.name === name}
            onClick={() => choose(option.name)}
            className={`rounded-lg border bg-white p-4 text-left shadow-sm ${
              option.name === name ? 'border-indigo-600 ring-1 ring-indigo-600' : 'border-gray-200'
            }`}
          >
            <span className="block text-sm font-medium text-gray-900">{option.title}</span>
            <span className="mt-1 block text-sm text-gray-500">{option.description}</span>
          </button>
        ))}
      </div>

      <div className="my-5 flex flex-wrap items-end gap-3">
        {chosen.dated && (
          <>
            <label className="text-sm">
              <span className="mb-1 block text-gray-600">From</span>
              <input
                type="date"
                value={from}
                onChange={(event) => setFrom(event.target.value)}
                className="rounded-md border border-gray-300 px-3 py-2 text-sm"
              />
            </label>
            <label className="text-sm">
              <span className="mb-1 block text-gray-600">To</span>
              <input
                type="date"
                value={to}
                onChange={(event) => setTo(event.target.value)}
                className="rounded-md border border-gray-300 px-3 py-2 text-sm"
              />
            </label>
          </>
        )}
        <button
          type="button"
          disabled={preview.isPending}
          onClick={() => preview.mutate()}
          className="rounded-md border border-gray-300 bg-white px-3 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-50"
        >
          Show
        </button>
        <button
          type="button"
          disabled={download.isPending}
          onClick={() => download.mutate()}
          className="rounded-md bg-indigo-600 px-3 py-2 text-sm font-medium text-white hover:bg-indigo-500 disabled:opacity-50"
        >
          Download CSV
        </button>
        {chosen.dated && !from && !to && (
          <p className="pb-2 text-sm text-gray-500">Without dates, the last 30 days.</p>
        )}
      </div>

      {preview.isPending && <Spinner label="Running the report" />}
      {error && <ErrorNotice error={error} />}

      {report && (
        <Card className="overflow-x-auto">
          <p className="border-b border-gray-200 px-4 py-3 text-sm text-gray-500">
            {report.total} {report.total === 1 ? 'row' : 'rows'}
            {report.total > PREVIEW_ROWS && `, the first ${PREVIEW_ROWS} shown`}. Run{' '}
            {formatDate(report.generated_at)}.
          </p>
          {report.data.length === 0 ? (
            <EmptyState message="Nothing to report." />
          ) : (
            <table className="min-w-full divide-y divide-gray-200 text-sm">
              <thead className="bg-gray-50 text-left text-xs uppercase tracking-wide text-gray-500">
                <tr>
                  {report.columns.map((column) => (
                    <th key={column} className="whitespace-nowrap px-4 py-2 font-medium">
                      {column.replace(/_/g, ' ')}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody className="divide-y divide-gray-100">
                {report.data.slice(0, PREVIEW_ROWS).map((row, index) => (
                  <tr key={index}>
                    {report.columns.map((column) => (
                      <td key={column} className="max-w-xs truncate px-4 py-2 text-gray-700">
                        {cell(row[column])}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </Card>
      )}
    </>
  );
}

function cell(value: string | number | boolean | null | undefined): string {
  if (value === null || value === undefined || value === '') return '-';
  if (typeof value === 'boolean') return value ? 'Yes' : 'No';
  if (typeof value === 'string' && /^\d{4}-\d\d-\d\dT/.test(value)) return formatDate(value);
  return String(value);
}
