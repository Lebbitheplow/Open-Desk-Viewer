import { describe, expect, it, vi, beforeEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter, Route, Routes } from 'react-router-dom';

import { apiClient, ApiError, type DeviceClaim } from '../lib/api';
import { renderRoute } from '../test/render';
import * as fx from '../test/fixtures';
import ClaimDevice from './ClaimDevice';

const pendingClaim: DeviceClaim = {
  id: '77777777-7777-7777-7777-777777777777',
  code: 'ABCD-EFGH',
  status: 'pending',
  rustdesk_id: '1442169725',
  hostname: 'samsung-SM-G986U',
  os: 'android / Android 13 SM-G986U',
  serial: '09b39e0175cfbc9b',
  client_ip: '192.168.1.74',
  expires_at: '2026-12-09T18:00:00Z',
  created_at: '2026-12-09T17:50:00Z',
};

beforeEach(() => {
  vi.restoreAllMocks();
});

describe('ClaimDevice', () => {
  it('shows what the device reported, so the approver can recognise it', async () => {
    vi.spyOn(apiClient, 'getDeviceClaim').mockResolvedValue(pendingClaim);
    vi.spyOn(apiClient, 'getCustomers').mockResolvedValue(fx.page([fx.customer]));
    vi.spyOn(apiClient, 'getDeviceGroups').mockResolvedValue(fx.page([fx.deviceGroup]));

    renderRoute('/claim/:code', <ClaimDevice />, '/claim/ABCD-EFGH');

    expect(await screen.findByText('samsung-SM-G986U')).toBeInTheDocument();
    expect(screen.getByText('09b39e0175cfbc9b')).toBeInTheDocument();
    expect(screen.getByText('192.168.1.74')).toBeInTheDocument();
  });

  it('approves into the chosen customer and group', async () => {
    vi.spyOn(apiClient, 'getDeviceClaim').mockResolvedValue(pendingClaim);
    vi.spyOn(apiClient, 'getCustomers').mockResolvedValue(fx.page([fx.customer]));
    vi.spyOn(apiClient, 'getLocations').mockResolvedValue(fx.page([]));
    vi.spyOn(apiClient, 'getDeviceGroups').mockResolvedValue(fx.page([fx.deviceGroup]));
    const approve = vi
      .spyOn(apiClient, 'approveDeviceClaim')
      .mockResolvedValue({ ...pendingClaim, status: 'approved' });

    renderRoute('/claim/:code', <ClaimDevice />, '/claim/ABCD-EFGH');

    const button = await screen.findByRole('button', { name: 'Approve and enrol' });
    // Nothing can be approved until a customer is chosen.
    expect(button).toBeDisabled();

    const [customer, , group] = screen.getAllByRole('combobox');
    await screen.findByRole('option', { name: fx.customer.name });
    await userEvent.selectOptions(customer, fx.customer.id);
    await screen.findByRole('option', { name: fx.deviceGroup.name });
    await userEvent.selectOptions(group, fx.deviceGroup.id);
    await userEvent.click(button);

    await waitFor(() =>
      expect(approve).toHaveBeenCalledWith('ABCD-EFGH', {
        customer_id: fx.customer.id,
        location_id: undefined,
        device_group_id: fx.deviceGroup.id,
      }),
    );
  });

  it('says plainly when no device is waiting with the code', async () => {
    vi.spyOn(apiClient, 'getDeviceClaim').mockRejectedValue(
      new ApiError(404, 'no device is waiting with that code'),
    );

    renderRoute('/claim/:code', <ClaimDevice />, '/claim/ZZZZ-ZZZZ');

    expect(await screen.findByText(/No device is waiting with the code/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Approve and enrol' })).not.toBeInTheDocument();
  });

  it('does not offer to approve a claim that was already decided', async () => {
    vi.spyOn(apiClient, 'getDeviceClaim').mockResolvedValue({ ...pendingClaim, status: 'consumed' });

    renderRoute('/claim/:code', <ClaimDevice />, '/claim/ABCD-EFGH');

    expect(await screen.findByText('Approved')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Approve and enrol' })).not.toBeInTheDocument();
  });

  it('takes a typed code to the review page', async () => {
    const lookup = vi.spyOn(apiClient, 'getDeviceClaim').mockResolvedValue(pendingClaim);
    vi.spyOn(apiClient, 'getCustomers').mockResolvedValue(fx.page([fx.customer]));
    vi.spyOn(apiClient, 'getDeviceGroups').mockResolvedValue(fx.page([fx.deviceGroup]));

    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={['/claim']}>
          <Routes>
            <Route path="/claim" element={<ClaimDevice />} />
            <Route path="/claim/:code" element={<ClaimDevice />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    await userEvent.type(screen.getByRole('textbox', { name: 'Registration code' }), 'abcd-efgh');
    await userEvent.click(screen.getByRole('button', { name: 'Continue' }));

    expect(await screen.findByText('samsung-SM-G986U')).toBeInTheDocument();
    expect(lookup).toHaveBeenCalledWith('ABCD-EFGH');
  });
});
