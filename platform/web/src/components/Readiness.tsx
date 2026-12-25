import type { Grant, Readiness } from '../lib/api';
import { Card } from './ui';

/** What each missing grant means for a technician, and where it is switched on. */
const grants: Record<Grant, { name: string; without: string; fix: string }> = {
  accessibility: {
    name: 'Accessibility service',
    without: 'You can see the screen at best, and taps and typing do nothing.',
    fix: 'Settings, Accessibility, Installed apps, then switch the app on.',
  },
  battery_exempt: {
    name: 'Battery exemption',
    without: 'Android stops the app while the device is idle, and it drops offline.',
    fix: 'Settings, Apps, the app, Battery, then choose Unrestricted.',
  },
  overlay: {
    name: 'Display over other apps',
    without: 'The app cannot start by itself after the device restarts.',
    fix: 'Settings, Apps, the app, Display over other apps, then allow it.',
  },
};

/** Drawn only when something is wrong. A list full of ticks says nothing. */
export function SetupBadge({ readiness }: { readiness?: Readiness }) {
  if (!readiness || readiness.ready) return null;
  return (
    <span
      title={`Missing: ${readiness.missing.map((grant) => grants[grant].name).join(', ')}`}
      className="ml-2 inline-flex whitespace-nowrap rounded-full bg-amber-100 px-2 py-0.5 text-xs font-medium text-amber-800"
    >
      Setup incomplete
    </span>
  );
}

export function SetupCard({ readiness }: { readiness: Readiness }) {
  const phone = [readiness.manufacturer, readiness.model].filter(Boolean).join(' ');
  const about = [phone, readiness.os_version && `Android ${readiness.os_version}`]
    .filter(Boolean)
    .join(', ');

  return (
    <Card className="mt-6 p-5">
      <h2 className="text-base font-medium text-gray-900">
        {readiness.ready ? 'Ready for unattended access' : 'Setup incomplete'}
      </h2>
      <p className="mt-1 text-sm text-gray-500">
        {readiness.ready
          ? 'You can connect and take control with nobody at the device.'
          : 'Somebody at the device has to change this. The app shows the same list, with a button for each.'}
      </p>

      {readiness.missing.length > 0 && (
        <ul className="mt-4 space-y-3">
          {readiness.missing.map((grant) => (
            <li key={grant} className="rounded-md border border-amber-200 bg-amber-50 p-3 text-sm">
              <p className="font-medium text-amber-900">{grants[grant].name}</p>
              <p className="mt-0.5 text-amber-800">{grants[grant].without}</p>
              <p className="mt-0.5 text-amber-800">{grants[grant].fix}</p>
            </li>
          ))}
        </ul>
      )}

      <dl className="mt-4 grid grid-cols-2 gap-y-2 text-sm sm:max-w-md">
        {about && (
          <>
            <dt className="text-gray-500">Device</dt>
            <dd className="text-gray-900">{about}</dd>
          </>
        )}
        <dt className="text-gray-500">Screen</dt>
        <dd className="text-gray-900">{readiness.locked ? 'Locked' : 'Unlocked'}</dd>
        {readiness.capture_mode && (
          <>
            <dt className="text-gray-500">Picture</dt>
            <dd className="text-gray-900">
              {readiness.capture_mode === 'projection' ? 'Full speed' : 'A few frames a second'}
            </dd>
          </>
        )}
      </dl>
    </Card>
  );
}
