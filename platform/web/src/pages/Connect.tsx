import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react';
import { useMutation } from '@tanstack/react-query';
import { Link, useParams, useSearchParams } from 'react-router-dom';

import { apiClient } from '../lib/api';
import { Screen } from '../viewer/Screen';
import { Toolbar } from '../viewer/Toolbar';
import { useViewer, type Viewer } from '../viewer/useViewer';

/** The remote screen of one device, on a page of its own. */
export default function Connect() {
  const { deviceId = '' } = useParams();
  const [search, setSearch] = useSearchParams();
  const viewOnly = search.get('view') === '1';
  const [actualSize, setActualSize] = useState(false);

  const page = useRef<HTMLDivElement>(null);
  const canvas = useRef<HTMLCanvasElement>(null);
  const surface = useRef<HTMLDivElement>(null);
  const overlay = useRef<HTMLImageElement>(null);
  const keyboard = useRef<HTMLTextAreaElement>(null);

  const viewer = useViewer(deviceId, viewOnly, { canvas, surface, overlay });
  const { state, session, connection } = viewer;
  const live = state.phase === 'live';
  const title = session?.device_name ?? 'Remote screen';

  useEffect(() => {
    const previous = document.title;
    document.title = title;
    return () => {
      document.title = previous;
    };
  }, [title]);

  // Ctrl+W meant for the device closes this tab instead, and a page cannot
  // prevent that. It can ask first.
  useEffect(() => {
    if (!live || viewOnly) return;
    const ask = (event: BeforeUnloadEvent) => event.preventDefault();
    window.addEventListener('beforeunload', ask);
    return () => window.removeEventListener('beforeunload', ask);
  }, [live, viewOnly]);

  async function toggleFullscreen() {
    if (document.fullscreenElement) {
      await document.exitFullscreen();
      return;
    }
    await page.current?.requestFullscreen();
    // Where the browser allows it, Alt+Tab, Escape and the rest go to the
    // device while the page fills the screen.
    const locks = navigator as { keyboard?: { lock?: () => Promise<void> } };
    await locks.keyboard?.lock?.().catch(() => undefined);
    keyboard.current?.focus();
  }

  return (
    <div ref={page} className="flex h-screen flex-col bg-gray-950">
      <Toolbar
        title={title}
        customer={session?.customer_name}
        state={state}
        connection={connection}
        viewOnly={viewOnly}
        actualSize={actualSize}
        onActualSize={setActualSize}
        onTakeControl={() => setSearch({})}
        onFullscreen={() => void toggleFullscreen()}
        keyboard={keyboard}
      />
      {live && state.notice && (
        <div role="alert" className="flex items-center justify-between gap-4 bg-amber-100 px-4 py-2 text-sm text-amber-900">
          <span>{state.notice}</span>
          <button type="button" onClick={() => connection?.dismissNotice()} className="font-medium underline">
            Dismiss
          </button>
        </div>
      )}
      <div className="relative flex min-h-0 flex-1 flex-col">
        <Screen
          connection={connection}
          state={state}
          viewOnly={viewOnly}
          actualSize={actualSize}
          canvas={canvas}
          surface={surface}
          overlay={overlay}
          keyboard={keyboard}
        />
        {!live && (
          <div className="absolute inset-0 flex items-center justify-center overflow-auto p-4">
            <Status viewer={viewer} deviceId={deviceId} />
          </div>
        )}
      </div>
    </div>
  );
}

function Panel({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <section aria-live="polite" className="w-full max-w-md rounded-lg bg-white p-6 shadow-xl">
      <h2 className="text-base font-semibold text-gray-900">{title}</h2>
      {children}
    </section>
  );
}

const primary =
  'rounded-md bg-indigo-600 px-3 py-2 text-sm font-medium text-white hover:bg-indigo-500 disabled:opacity-50';
const secondary =
  'rounded-md border border-gray-300 px-3 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50';

function Status({ viewer, deviceId }: { viewer: Viewer; deviceId: string }) {
  const { state, connection, reconnecting, session } = viewer;

  switch (state.phase) {
    case 'password':
      return (
        <Panel title="Sign in to the device">
          <p className="mt-2 text-sm text-gray-600">{state.prompt}</p>
          <SecretForm
            key="password"
            label="Device password"
            type="password"
            submit="Connect"
            onSubmit={(value) => void connection?.submitPassword(value)}
          />
          <button
            type="button"
            onClick={() => connection?.askForApproval()}
            className="mt-3 text-sm text-indigo-600 hover:underline"
          >
            Ask someone at the device to accept instead
          </button>
        </Panel>
      );
    case 'two_factor':
      return (
        <Panel title="The device asks for a code">
          <p className="mt-2 text-sm text-gray-600">
            {state.prompt ?? 'Enter the code from the authenticator app set up for this device.'}
          </p>
          <SecretForm
            key="code"
            label="Code"
            type="text"
            submit="Continue"
            onSubmit={(value) => connection?.submitCode(value)}
          />
        </Panel>
      );
    case 'approval':
      return (
        <Panel title="Waiting for the device">
          <p className="mt-2 text-sm text-gray-600">
            Someone at the device has to accept this connection.
          </p>
        </Panel>
      );
    case 'ended':
      return <Ended viewer={viewer} deviceId={deviceId} />;
    default:
      return (
        <Panel title={reconnecting ? 'Reconnecting' : 'Connecting'}>
          <p role="status" className="mt-2 flex items-center gap-3 text-sm text-gray-600">
            <span className="h-5 w-5 animate-spin rounded-full border-2 border-gray-300 border-t-indigo-600" />
            {state.phase === 'authenticating'
              ? 'Signing in to the device.'
              : `Reaching ${session?.device_name ?? 'the device'}.`}
          </p>
        </Panel>
      );
  }
}

function SecretForm({
  label,
  type,
  submit,
  onSubmit,
}: {
  label: string;
  type: 'password' | 'text';
  submit: string;
  onSubmit: (value: string) => void;
}) {
  function handle(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const value = new FormData(event.currentTarget).get('secret');
    if (typeof value === 'string' && value) onSubmit(value);
  }
  return (
    <form onSubmit={handle} className="mt-4 flex items-end gap-2">
      <label className="flex-1 text-sm">
        <span className="mb-1 block text-gray-600">{label}</span>
        <input
          name="secret"
          type={type}
          required
          autoFocus
          // Neither belongs to the technician, so neither should be saved.
          autoComplete="off"
          className="w-full rounded-md border border-gray-300 px-3 py-2 text-sm"
        />
      </label>
      <button type="submit" className={primary}>
        {submit}
      </button>
    </form>
  );
}

function Ended({ viewer, deviceId }: { viewer: Viewer; deviceId: string }) {
  const { state, session, wasLive, connect } = viewer;
  const note = useMutation({
    mutationFn: ({ id, text }: { id: string; text: string }) => apiClient.setViewerSessionNote(id, text),
  });

  return (
    <Panel title={wasLive ? 'Connection ended' : 'Could not connect'}>
      <p className="mt-2 text-sm text-gray-600">{state.ended?.message}</p>

      {wasLive && session && (
        <form
          className="mt-4"
          onSubmit={(event) => {
            event.preventDefault();
            const text = new FormData(event.currentTarget).get('note');
            if (typeof text === 'string') note.mutate({ id: session.id, text });
          }}
        >
          <label className="text-sm">
            <span className="mb-1 block text-gray-600">What was done (kept with the connection record)</span>
            <textarea
              name="note"
              rows={3}
              maxLength={2000}
              className="w-full rounded-md border border-gray-300 px-3 py-2 text-sm"
            />
          </label>
          <div className="mt-2 flex items-center gap-3">
            <button type="submit" disabled={note.isPending} className={secondary}>
              Save note
            </button>
            {note.isSuccess && <span className="text-sm text-green-700">Saved</span>}
            {note.error && (
              <span role="alert" className="text-sm text-red-700">
                {note.error.message}
              </span>
            )}
          </div>
        </form>
      )}

      <div className="mt-5 flex gap-2 border-t border-gray-200 pt-4">
        <button type="button" onClick={connect} className={primary}>
          Connect again
        </button>
        <Link to={`/devices/${deviceId}`} className={secondary}>
          Device details
        </Link>
        <Link to="/devices" className={secondary}>
          All devices
        </Link>
      </div>
    </Panel>
  );
}
