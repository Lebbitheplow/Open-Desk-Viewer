import { beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { AppRoutes } from '../App';
import { apiClient, ApiError } from '../lib/api';
import { renderPage, renderRoute } from '../test/render';
import * as fx from '../test/fixtures';

import Connect from './Connect';
import Customers from './Customers';
import DeviceDetail from './DeviceDetail';
import Devices from './Devices';
import Sessions from './Sessions';
import Settings from './Settings';
import Users from './Users';

const auth = { user: undefined, signinRedirect: vi.fn(), signoutRedirect: vi.fn() };
vi.mock('react-oidc-context', () => ({ useAuth: () => auth }));

beforeEach(() => {
  vi.restoreAllMocks();
  vi.spyOn(apiClient, 'getMe').mockResolvedValue(fx.administrator);
  vi.spyOn(apiClient, 'getDeviceConnectivity').mockResolvedValue(fx.page([]));
});

describe('what a technician is offered', () => {
  beforeEach(() => {
    vi.spyOn(apiClient, 'getMe').mockResolvedValue(fx.technician);
    vi.spyOn(apiClient, 'getCustomers').mockRejectedValue(new ApiError(403, 'not authorised'));
  });

  it('leaves out the pages they cannot use', async () => {
    vi.spyOn(apiClient, 'getDevices').mockResolvedValue(fx.page([fx.device]));
    renderPage(<AppRoutes />, { route: '/devices' });

    const navigation = await screen.findByRole('navigation');
    await waitFor(() => expect(within(navigation).queryByText('Users')).not.toBeInTheDocument());
    expect(within(navigation).getByText('Devices')).toBeInTheDocument();
    expect(within(navigation).getByText('Live sessions')).toBeInTheDocument();
    expect(within(navigation).queryByText('Enrollment')).not.toBeInTheDocument();
    expect(within(navigation).queryByText('Alerts')).not.toBeInTheDocument();
    expect(within(navigation).queryByText('Reports')).not.toBeInTheDocument();
  });

  it('does not offer to manage a device', async () => {
    vi.spyOn(apiClient, 'getDevice').mockResolvedValue(fx.deviceDetail);
    vi.spyOn(apiClient, 'getDeviceSessions').mockResolvedValue(fx.page([]));
    renderRoute('/devices/:id', <DeviceDetail />, `/devices/${fx.device.id}`);

    await screen.findByRole('link', { name: 'Connect to acme-hq-01' });
    await waitFor(() => expect(screen.queryByText('Manage this device')).not.toBeInTheDocument());
  });
});

describe('finding a device', () => {
  beforeEach(() => {
    vi.spyOn(apiClient, 'getCustomers').mockResolvedValue(fx.page([fx.customer]));
  });

  it('shows whose it is, and connects in a tab of its own', async () => {
    vi.spyOn(apiClient, 'getDevices').mockResolvedValue(
      fx.page([
        { ...fx.device, contact_name: 'Dana Reyes', contact_phone: '555 0100', location_name: 'Head office' },
      ]),
    );
    renderPage(<Devices />);

    expect(await screen.findByText('Dana Reyes, 555 0100')).toBeInTheDocument();
    expect(screen.getByText('Head office')).toBeInTheDocument();
    const connect = screen.getByRole('link', { name: 'Connect to acme-hq-01' });
    expect(connect).toHaveAttribute('href', `/connect/${fx.device.id}`);
    expect(connect).toHaveAttribute('target', '_blank');
  });

  it('starts from the search in the address, online devices first', async () => {
    const getDevices = vi.spyOn(apiClient, 'getDevices').mockResolvedValue(fx.page([fx.device]));
    renderPage(<Devices />, { route: '/devices?q=dana&connectivity=ONLINE' });

    await screen.findByText('acme-hq-01');
    expect(getDevices).toHaveBeenCalledWith(
      expect.objectContaining({ q: 'dana', connectivity: 'ONLINE', sort: 'online' }),
    );
    expect(screen.getByLabelText('Search devices')).toHaveValue('dana');
  });

  it('does not offer to connect to a device nobody has claimed', async () => {
    vi.spyOn(apiClient, 'getDevices').mockResolvedValue(fx.page([fx.discoveredDevice]));
    renderPage(<Devices />);
    await screen.findByText('unclaimed-01');
    expect(screen.queryByRole('link', { name: /^Connect/ })).not.toBeInTheDocument();
  });
});

describe('managing a device', () => {
  it('drops the old groups when the customer changes', async () => {
    const other = { ...fx.customer, id: 'other', name: 'Globex' };
    vi.spyOn(apiClient, 'getDevice').mockResolvedValue(fx.deviceDetail);
    vi.spyOn(apiClient, 'getDeviceSessions').mockResolvedValue(fx.page([]));
    vi.spyOn(apiClient, 'getCustomers').mockResolvedValue(fx.page([fx.customer, other]));
    vi.spyOn(apiClient, 'getLocations').mockResolvedValue(fx.page([]));
    vi.spyOn(apiClient, 'getDeviceGroups').mockResolvedValue(fx.page([fx.deviceGroup]));
    const reassign = vi.spyOn(apiClient, 'reassignDevice').mockResolvedValue({ success: true });
    renderRoute('/devices/:id', <DeviceDetail />, `/devices/${fx.device.id}`);

    await userEvent.click(await screen.findByRole('button', { name: 'Manage' }));
    const group = await screen.findByRole('checkbox', { name: 'Acme HQ' });
    expect(group).toBeChecked();
    await userEvent.selectOptions(screen.getByLabelText('Customer'), 'Globex');
    expect(group).not.toBeChecked();
    await userEvent.click(screen.getByRole('button', { name: 'Save assignment' }));

    expect(reassign).toHaveBeenCalledWith(fx.device.id, {
      customer_id: 'other',
      location_id: undefined,
      device_group_ids: [],
    });
  });

  it('disables a device', async () => {
    vi.spyOn(apiClient, 'getDevice').mockResolvedValue(fx.deviceDetail);
    vi.spyOn(apiClient, 'getDeviceSessions').mockResolvedValue(fx.page([]));
    const update = vi.spyOn(apiClient, 'updateDevice').mockResolvedValue({ success: true });
    renderRoute('/devices/:id', <DeviceDetail />, `/devices/${fx.device.id}`);

    await userEvent.click(await screen.findByRole('button', { name: 'Manage' }));
    await userEvent.click(screen.getByRole('button', { name: 'Disable' }));
    expect(update).toHaveBeenCalledWith(fx.device.id, { state: 'DISABLED' });
  });
});

describe('Sessions', () => {
  it('lists who is connected and ends a session', async () => {
    vi.spyOn(apiClient, 'getViewerSessions').mockResolvedValue(fx.page([fx.liveSession]));
    const end = vi.spyOn(apiClient, 'terminateViewerSession').mockResolvedValue({ success: true });
    renderPage(<Sessions />);

    expect(await screen.findByText('Tech One')).toBeInTheDocument();
    expect(screen.getByText('203.0.113.7')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'End session' }));
    expect(end).toHaveBeenCalledWith(fx.liveSession.id);
  });

  it('ends a session made with the RustDesk app through its device', async () => {
    vi.spyOn(apiClient, 'getViewerSessions').mockResolvedValue(
      fx.page([
        {
          ...fx.liveSession,
          user_id: undefined,
          user_name: undefined,
          user_email: undefined,
          conn_id: 1002,
          connected_from: 'Pat (123456789) from 203.0.113.9',
        },
      ])
    );
    const end = vi.spyOn(apiClient, 'disconnectConnection').mockResolvedValue({ queued: 1 });
    renderPage(<Sessions />);

    expect(await screen.findByText('Pat (123456789) from 203.0.113.9')).toBeInTheDocument();
    expect(screen.getByText('RustDesk app')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'End session' }));
    expect(end).toHaveBeenCalledWith(fx.device.id, 1002);
  });
});

describe('account controls', () => {
  beforeEach(() => {
    vi.spyOn(apiClient, 'getSettings').mockResolvedValue(fx.settings);
    vi.spyOn(apiClient, 'getUsers').mockResolvedValue(fx.page([fx.user]));
    vi.spyOn(apiClient, 'getAccount').mockResolvedValue({
      ...fx.account,
      // As Keycloak reports it: a locked account is also not enabled.
      enabled: false,
      locked_out: true,
    });
  });

  it('shows the state of the account, and a new password once', async () => {
    vi.spyOn(window, 'confirm').mockReturnValue(true);
    vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    vi.spyOn(apiClient, 'resetPassword').mockResolvedValue({ temporary_password: 'one-time-secret' });
    const unlock = vi.spyOn(apiClient, 'unlockUser').mockResolvedValue({ success: true });
    renderPage(<Users />);

    await userEvent.click(await screen.findByRole('button', { name: 'Account' }));
    expect(await screen.findByText('Locked after too many attempts')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Unlock' }));
    expect(unlock).toHaveBeenCalledWith(fx.user.id);

    await userEvent.click(screen.getByRole('button', { name: 'Reset password' }));
    expect(await screen.findByText('one-time-secret')).toBeInTheDocument();
  });

  it('does nothing when the question is answered no', async () => {
    vi.spyOn(window, 'confirm').mockReturnValue(false);
    const reset = vi.spyOn(apiClient, 'resetMfa').mockResolvedValue({ success: true });
    renderPage(<Users />);
    await userEvent.click(await screen.findByRole('button', { name: 'Account' }));
    await userEvent.click(await screen.findByRole('button', { name: 'Reset two-step sign-in' }));
    expect(reset).not.toHaveBeenCalled();
  });

  it('keeps administrators out of reach of a support manager', async () => {
    vi.spyOn(apiClient, 'getMe').mockResolvedValue({
      ...fx.administrator,
      roles: ['Support Manager'],
      permissions: { ...fx.administrator.permissions, manage_administrators: false },
    });
    vi.spyOn(apiClient, 'getUsers').mockResolvedValue(
      fx.page([{ ...fx.user, roles: ['Administrator'] }]),
    );
    renderPage(<Users />);
    await screen.findByText('Tech One');
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: 'Deactivate' })).not.toBeInTheDocument(),
    );
    expect(screen.queryByRole('option', { name: 'Administrator' })).not.toBeInTheDocument();
  });
});

describe('A sign-in that was ended elsewhere', () => {
  it('is explained, with a way back to the same page', async () => {
    vi.spyOn(apiClient, 'getViewerSessions').mockRejectedValue(new ApiError(401, 'invalid token'));
    renderPage(<Sessions />);

    expect(await screen.findByText('You have been signed out')).toBeInTheDocument();
    expect(screen.queryByText('invalid token')).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Sign in again' }));
    expect(auth.signinRedirect).toHaveBeenCalledWith({ state: { returnTo: '/' } });
  });
});

describe('Customers', () => {
  it('saves the contact a technician will search for', async () => {
    vi.spyOn(apiClient, 'getCustomers').mockResolvedValue(fx.page([fx.customer]));
    const update = vi.spyOn(apiClient, 'updateCustomer').mockResolvedValue(fx.customer);
    renderPage(<Customers />);

    await userEvent.click(await screen.findByRole('button', { name: 'Edit' }));
    await userEvent.type(screen.getByLabelText('Phone'), '555 0100');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(update).toHaveBeenCalledWith(
      fx.customer.id,
      expect.objectContaining({ name: 'Acme', contact_phone: '555 0100' }),
    );
  });
});

describe('Connect', () => {
  const show = () =>
    renderRoute('/connect/:deviceId', <Connect />, `/connect/${fx.device.id}`);

  it('says so when the browser cannot decode video', async () => {
    const create = vi.spyOn(apiClient, 'createViewerSession');
    show();
    expect(await screen.findByText(/This browser cannot show the remote screen/)).toBeInTheDocument();
    expect(create).not.toHaveBeenCalled();
  });

  it('explains a refusal from the API', async () => {
    vi.stubGlobal('VideoDecoder', {
      isConfigSupported: () => Promise.resolve({ supported: true }),
    });
    vi.spyOn(apiClient, 'createViewerSession').mockRejectedValue(
      new ApiError(403, 'not authorised for this device'),
    );
    show();
    expect(await screen.findByText(/it has been disabled/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Connect again' })).toBeInTheDocument();
    vi.unstubAllGlobals();
  });
});

describe('API keys', () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    vi.spyOn(apiClient, 'getSettings').mockResolvedValue(fx.settings);
  });

  it('shows a new key once, and asks before stopping one', async () => {
    vi.spyOn(apiClient, 'getMe').mockResolvedValue(fx.administrator);
    vi.spyOn(apiClient, 'getApiKeys').mockResolvedValue({ data: [fx.apiKey], total: 1 });
    const create = vi.spyOn(apiClient, 'createApiKey').mockResolvedValue({ id: 'k', key: 'odv_key_secret' });
    const revoke = vi.spyOn(apiClient, 'revokeApiKey').mockResolvedValue({ success: true });
    renderPage(<Settings />);

    await userEvent.type(await screen.findByLabelText('What it is for'), 'CRM');
    await userEvent.selectOptions(screen.getByLabelText('Access'), 'Read and change');
    await userEvent.selectOptions(screen.getByLabelText('Expires'), 'Never');
    await userEvent.click(screen.getByRole('button', { name: 'Create key' }));
    expect(create).toHaveBeenCalledWith({ name: 'CRM', can_write: true, expires_in_days: undefined });
    expect(await screen.findByText('odv_key_secret')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'I have copied it' }));
    expect(screen.queryByText('odv_key_secret')).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole('button', { name: 'Revoke' }));
    expect(revoke).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole('button', { name: 'Confirm: stop Inventory sync' }));
    expect(revoke).toHaveBeenCalledWith(fx.apiKey.id);
  });

  it('is not offered to a technician', async () => {
    vi.spyOn(apiClient, 'getMe').mockResolvedValue(fx.technician);
    const keys = vi.spyOn(apiClient, 'getApiKeys');
    renderPage(<Settings />);
    await screen.findByText('Audit retention');
    expect(screen.queryByText('API keys')).not.toBeInTheDocument();
    expect(keys).not.toHaveBeenCalled();
  });
});
