import { beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { apiClient } from '../lib/api';
import { formatDuration } from '../lib/format';
import { renderPage, renderRoute } from '../test/render';
import * as fx from '../test/fixtures';

import Alerts from './Alerts';
import ClaimDevice from './ClaimDevice';
import Dashboard from './Dashboard';
import DeviceDetail from './DeviceDetail';
import Devices from './Devices';
import Reports from './Reports';

vi.mock('react-oidc-context', () => ({ useAuth: () => ({ signinRedirect: vi.fn() }) }));

const incomplete = { ...fx.readiness, ready: false, missing: ['accessibility' as const] };

beforeEach(() => {
  vi.restoreAllMocks();
  vi.spyOn(apiClient, 'getMe').mockResolvedValue(fx.administrator);
  vi.spyOn(apiClient, 'getSettings').mockResolvedValue(fx.settings);
  vi.spyOn(apiClient, 'getCustomers').mockResolvedValue(fx.page([fx.customer]));
  vi.spyOn(apiClient, 'getDeviceSessions').mockResolvedValue(fx.page([]));
  vi.spyOn(apiClient, 'getDeviceConnectivity').mockResolvedValue(fx.page([]));
});

describe('whether a device is ready for unattended access', () => {
  it('marks only the devices that are not, and filters by it', async () => {
    const getDevices = vi.spyOn(apiClient, 'getDevices').mockResolvedValue(
      fx.page([
        { ...fx.device, readiness: incomplete },
        { ...fx.device, id: 'ready', name: 'ready-01', readiness: fx.readiness },
        { ...fx.device, id: 'desktop', name: 'desktop-01' },
      ]),
    );
    renderPage(<Devices />, { route: '/devices?setup=incomplete' });

    await screen.findByText('desktop-01');
    const badges = screen.getAllByText('Setup incomplete', { selector: 'span' });
    expect(badges).toHaveLength(1);
    expect(badges[0]).toHaveAttribute('title', 'Missing: Accessibility service');
    expect(getDevices).toHaveBeenCalledWith(expect.objectContaining({ setup: 'incomplete' }));
  });

  it('says what is missing and where to switch it on', async () => {
    vi.spyOn(apiClient, 'getDevice').mockResolvedValue({ ...fx.deviceDetail, readiness: incomplete });
    renderRoute('/devices/:id', <DeviceDetail />, `/devices/${fx.device.id}`);

    expect(await screen.findByRole('heading', { name: 'Setup incomplete' })).toBeInTheDocument();
    expect(screen.getByText('Accessibility service')).toBeInTheDocument();
    expect(screen.queryByText('Battery exemption')).not.toBeInTheDocument();
    expect(screen.getByText('samsung SM-G986U, Android 13')).toBeInTheDocument();
  });

  it('claims nothing about a device that does not report it', async () => {
    vi.spyOn(apiClient, 'getDevice').mockResolvedValue(fx.deviceDetail);
    renderRoute('/devices/:id', <DeviceDetail />, `/devices/${fx.device.id}`);

    await screen.findByRole('heading', { name: 'acme-hq-01' });
    expect(screen.queryByText(/unattended access/)).not.toBeInTheDocument();
  });

  it('is counted on the dashboard', async () => {
    vi.spyOn(apiClient, 'getDashboard').mockResolvedValue({
      ...fx.dashboard,
      stats: { ...fx.dashboard.stats, setup_incomplete: 2 },
    });
    renderPage(<Dashboard />);
    expect(await screen.findByRole('link', { name: 'Show them' })).toHaveAttribute(
      'href',
      '/devices?setup=incomplete',
    );
  });
});

describe('what a connection may do', () => {
  it('sends the choices, clears the ones withdrawn and keeps the rest', async () => {
    vi.spyOn(apiClient, 'getDevice').mockResolvedValue(fx.deviceDetail);
    vi.spyOn(apiClient, 'getDeviceStrategy').mockResolvedValue({
      config_options: { 'enable-audio': 'N', 'verification-method': 'use-permanent-password' },
      modified_at: 1,
    });
    const save = vi
      .spyOn(apiClient, 'setDeviceStrategy')
      .mockResolvedValue({ config_options: {}, modified_at: 2 });
    renderRoute('/devices/:id', <DeviceDetail />, `/devices/${fx.device.id}`);

    await userEvent.click(await screen.findByRole('button', { name: 'Change' }));
    await userEvent.selectOptions(await screen.findByLabelText('Hear the device'), 'Leave to the device');
    await userEvent.selectOptions(screen.getByLabelText('Transfer files'), 'Do not allow');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));

    expect(save).toHaveBeenCalledWith(fx.device.id, {
      'enable-audio': '',
      'enable-file-transfer': 'N',
      'verification-method': 'use-permanent-password',
    });
  });
});

describe('Alerts', () => {
  const outage = {
    id: 1,
    device_id: fx.device.id,
    device_name: fx.device.name,
    connectivity: 'OFFLINE',
    previous_duration_seconds: 3700,
    occurred_at: '2026-08-12T09:00:00Z',
  };

  it('opens on the devices that went offline', async () => {
    const events = vi.spyOn(apiClient, 'getConnectivityEvents').mockResolvedValue(fx.page([outage]));
    renderPage(<Alerts />);

    expect(await screen.findByRole('link', { name: 'acme-hq-01' })).toBeInTheDocument();
    expect(screen.getByText('1h 1m')).toBeInTheDocument();
    expect(events).toHaveBeenCalledWith(expect.objectContaining({ connectivity: 'OFFLINE' }));
  });

  it('adds a webhook, and tests and pauses one', async () => {
    vi.spyOn(apiClient, 'getNotificationTargets').mockResolvedValue({
      data: [fx.notificationTarget],
      total: 1,
    });
    const create = vi.spyOn(apiClient, 'createNotificationTarget').mockResolvedValue({ id: 'x' });
    const test = vi.spyOn(apiClient, 'testNotificationTarget').mockResolvedValue({ queued: true });
    const update = vi
      .spyOn(apiClient, 'updateNotificationTarget')
      .mockResolvedValue({ enabled: false });
    renderPage(<Alerts />, { route: '/alerts?tab=webhooks' });

    await userEvent.click(await screen.findByRole('button', { name: 'Send a test' }));
    expect(test).toHaveBeenCalledWith(fx.notificationTarget.id);
    expect(await screen.findByText(/Test queued/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Pause' }));
    expect(update).toHaveBeenCalledWith(fx.notificationTarget.id, { enabled: false });

    await userEvent.type(screen.getByLabelText('Name'), 'Tickets');
    await userEvent.type(screen.getByLabelText('Address'), 'https://tickets.example.com/hook');
    await userEvent.click(await screen.findByLabelText('A device goes offline'));
    await userEvent.click(screen.getByRole('button', { name: 'Add webhook' }));
    await waitFor(() => expect(create).toHaveBeenCalled());
    expect(create.mock.calls[0][0]).toEqual({
      name: 'Tickets',
      url: 'https://tickets.example.com/hook',
      secret: undefined,
      event_types: ['device.offline'],
    });
  });

  it('lets an auditor look at webhooks and not change them', async () => {
    vi.spyOn(apiClient, 'getMe').mockResolvedValue({
      ...fx.technician,
      permissions: { ...fx.technician.permissions, view_fleet: true, connect: false },
    });
    vi.spyOn(apiClient, 'getNotificationTargets').mockResolvedValue({
      data: [fx.notificationTarget],
      total: 1,
    });
    renderPage(<Alerts />, { route: '/alerts?tab=webhooks' });

    expect(await screen.findByText('Operations')).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Remove' })).not.toBeInTheDocument());
    expect(screen.queryByText('Add a webhook')).not.toBeInTheDocument();
  });
});

describe('Reports', () => {
  it('runs nothing until asked, then shows the rows', async () => {
    const run = vi.spyOn(apiClient, 'getReport').mockResolvedValue({
      report: 'session-history',
      generated_at: '2026-08-12T09:00:00Z',
      columns: ['technician', 'connected_from'],
      total: 1,
      data: [{ technician: 'tech1@example.com', connected_from: null }],
    });
    renderPage(<Reports />);
    await userEvent.click(screen.getByRole('button', { name: /Session history/ }));
    expect(run).not.toHaveBeenCalled();

    await userEvent.type(screen.getByLabelText('From'), '2026-08-01');
    await userEvent.type(screen.getByLabelText('To'), '2026-08-01');
    await userEvent.click(screen.getByRole('button', { name: 'Show' }));

    expect(await screen.findByText('tech1@example.com')).toBeInTheDocument();
    expect(screen.getByText('connected from')).toBeInTheDocument();
    // One whole day, however it is written down.
    const { from, to } = run.mock.calls[0][1] ?? {};
    expect(Date.parse(to ?? '') - Date.parse(from ?? '')).toBe(24 * 60 * 60 * 1000);
  });

  it('offers the statistics only where they are switched on', async () => {
    const open = vi.spyOn(apiClient, 'openStatistics').mockRejectedValue(new Error('no'));
    const { unmount } = renderPage(<Reports />);
    await waitFor(() => expect(apiClient.getSettings).toHaveBeenCalled());
    expect(screen.queryByRole('button', { name: 'Open statistics' })).not.toBeInTheDocument();
    unmount();

    vi.spyOn(apiClient, 'getSettings').mockResolvedValue({ ...fx.settings, statistics: true });
    renderPage(<Reports />);
    await userEvent.click(await screen.findByRole('button', { name: 'Open statistics' }));
    expect(open).toHaveBeenCalled();
  });

  it('says why a download was refused', async () => {
    vi.spyOn(apiClient, 'downloadReport').mockRejectedValue(new Error('the report failed'));
    renderPage(<Reports />);
    await userEvent.click(screen.getByRole('button', { name: 'Download CSV' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('the report failed');
  });
});

describe('registering a device', () => {
  it('links to the app when the deployment says where it is', async () => {
    vi.spyOn(apiClient, 'getSettings').mockResolvedValue({
      ...fx.settings,
      client_download_url: 'https://files.example.com/app.apk',
    });
    renderPage(<ClaimDevice />);
    expect(await screen.findByRole('link', { name: 'https://files.example.com/app.apk' })).toBeInTheDocument();
  });
});

describe('formatDuration', () => {
  it.each([
    [undefined, '-'],
    [null, '-'],
    [0, '0s'],
    [59, '59s'],
    [61, '1m 1s'],
    [3700, '1h 1m'],
    [90000, '1d 1h'],
  ])('%s is %s', (seconds, text) => {
    expect(formatDuration(seconds)).toBe(text);
  });
});
