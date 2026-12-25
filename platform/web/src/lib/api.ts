// The typed client for /api/v1.

import type {
  AccountStatus,
  ApiKey,
  AuditEvent,
  ConnectivityEvent,
  Customer,
  CustomerInput,
  Dashboard,
  Device,
  DeviceClaim,
  DeviceDetail,
  DeviceGroup,
  DeviceObservation,
  DevicePassword,
  DeviceQuery,
  DeviceStrategy,
  EnrollmentToken,
  LiveSession,
  Location,
  Me,
  NotificationDelivery,
  NotificationTarget,
  Paginated,
  Report,
  ReportName,
  Session,
  Settings,
  SupportGroup,
  User,
  ViewerTicket,
} from './types';

export type * from './types';

/** The API returns {"error": "..."} on every failure path, so surface that. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
    this.name = 'ApiError';
  }
}

/**
 * getAccessToken is supplied by the auth layer at startup. The client does not
 * import the OIDC library itself: that would make every test that touches the
 * client need a configured identity provider.
 */
type TokenSource = () => string | undefined;

let tokenSource: TokenSource = () => undefined;

export function setTokenSource(source: TokenSource) {
  tokenSource = source;
}

const API_BASE_URL = import.meta.env.VITE_API_URL ?? '/api/v1';

function query(params: Record<string, string | number | undefined>): string {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== '') search.set(key, String(value));
  }
  const s = search.toString();
  return s ? `?${s}` : '';
}

export class ApiClient {
  constructor(private readonly baseUrl: string) {}

  /** send makes the request and turns any refusal into an ApiError. */
  private async send(endpoint: string, options: RequestInit = {}): Promise<Response> {
    const headers = new Headers(options.headers);
    headers.set('Content-Type', 'application/json');

    const token = tokenSource();
    if (token) headers.set('Authorization', `Bearer ${token}`);

    const response = await fetch(`${this.baseUrl}${endpoint}`, { ...options, headers });

    if (!response.ok) {
      // Every error path returns JSON, but a proxy in front of the API might
      // not, so falling back to the status text keeps the message useful.
      let message = response.statusText;
      try {
        const body: unknown = await response.json();
        if (
          typeof body === 'object' &&
          body !== null &&
          'error' in body &&
          typeof body.error === 'string'
        ) {
          message = body.error;
        }
      } catch {
        // keep statusText
      }
      throw new ApiError(response.status, message);
    }
    return response;
  }

  private async request<T>(endpoint: string, options: RequestInit = {}): Promise<T> {
    const response = await this.send(endpoint, options);
    if (response.status === 204) return undefined as T;
    // The cast is the one unchecked assumption in this client: nothing at
    // runtime proves the body matches T. It is written out rather than hidden
    // behind an implicit any so that adding runtime validation later has an
    // obvious place to go.
    return (await response.json()) as T;
  }

  // Dashboard -------------------------------------------------------------
  getDashboard = () => this.request<Dashboard>('/stats/dashboard');

  // Devices ---------------------------------------------------------------
  getDevices = (params: DeviceQuery = {}) =>
    this.request<Paginated<Device>>(`/devices${query({ ...params })}`);

  getDevice = (id: string) => this.request<DeviceDetail>(`/devices/${id}`);

  getDeviceSessions = (id: string, current = 1, pageSize = 20) =>
    this.request<Paginated<Session>>(`/devices/${id}/sessions${query({ current, pageSize })}`);

  updateDevice = (id: string, body: { name?: string; customer_id?: string; location_id?: string; state?: string }) =>
    this.request<{ success: boolean }>(`/devices/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(body),
    });

  claimDevice = (id: string, body: { customer_id: string; location_id?: string; name?: string }) =>
    this.request<{ success: boolean }>(`/devices/${id}/claim`, {
      method: 'POST',
      body: JSON.stringify(body),
    });

  reassignDevice = (
    id: string,
    body: { customer_id: string; location_id?: string; device_group_ids?: string[] },
  ) =>
    this.request<{ success: boolean }>(`/devices/${id}/reassign`, {
      method: 'POST',
      body: JSON.stringify(body),
    });

  connectDevice = (id: string) =>
    this.request<{ uri: string; rustdesk_id: string }>(`/devices/${id}/connect`, { method: 'POST' });

  /** Ends every connection to the device, whether it came from the browser or not. */
  disconnectDevice = (id: string) =>
    this.request<{ queued: number; browser_sessions_ended: number }>(`/devices/${id}/disconnect`, {
      method: 'POST',
    });

  /** Ends one connection made with the RustDesk client. The device hears of it on its next heartbeat. */
  disconnectConnection = (deviceId: string, connId: number) =>
    this.request<{ queued: number }>(`/devices/${deviceId}/disconnect`, {
      method: 'POST',
      body: JSON.stringify({ conn_ids: [connId] }),
    });

  deleteDevice = (id: string) =>
    this.request<{ success: boolean }>(`/devices/${id}`, { method: 'DELETE' });

  /**
   * Reading this is audited server-side, so it is deliberately not part of the
   * device detail query: the password is fetched when somebody asks for it, not
   * every time the page loads, or the audit trail would record a reveal for
   * every navigation.
   */
  getDevicePassword = (id: string) => this.request<DevicePassword>(`/devices/${id}/password`);

  rotateDevicePassword = (id: string) =>
    this.request<DevicePassword>(`/devices/${id}/password/rotate`, { method: 'POST' });

  // Customers -------------------------------------------------------------
  getCustomers = (current = 1, pageSize = 20, q?: string) =>
    this.request<Paginated<Customer>>(`/customers${query({ q, current, pageSize })}`);

  getCustomer = (id: string) => this.request<Customer>(`/customers/${id}`);

  createCustomer = (body: CustomerInput) =>
    this.request<Customer>('/customers', { method: 'POST', body: JSON.stringify(body) });

  updateCustomer = (id: string, body: Partial<CustomerInput>) =>
    this.request<Customer>(`/customers/${id}`, { method: 'PATCH', body: JSON.stringify(body) });

  deleteCustomer = (id: string) =>
    this.request<{ success: boolean }>(`/customers/${id}`, { method: 'DELETE' });

  getLocations = (customerId: string, current = 1, pageSize = 50) =>
    this.request<Paginated<Location>>(
      `/customers/${customerId}/locations${query({ current, pageSize })}`,
    );

  createLocation = (customerId: string, body: { name: string; address?: string }) =>
    this.request<Location>(`/customers/${customerId}/locations`, {
      method: 'POST',
      body: JSON.stringify(body),
    });

  deleteLocation = (customerId: string, locationId: string) =>
    this.request<{ success: boolean }>(`/customers/${customerId}/locations/${locationId}`, {
      method: 'DELETE',
    });

  // Device groups ---------------------------------------------------------
  getDeviceGroups = (current = 1, pageSize = 50) =>
    this.request<Paginated<DeviceGroup>>(`/device-groups${query({ current, pageSize })}`);

  createDeviceGroup = (body: { name: string; parent_id?: string }) =>
    this.request<DeviceGroup>('/device-groups', { method: 'POST', body: JSON.stringify(body) });

  updateDeviceGroup = (id: string, body: { name?: string; parent_id?: string }) =>
    this.request<DeviceGroup>(`/device-groups/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(body),
    });

  deleteDeviceGroup = (id: string) =>
    this.request<{ success: boolean }>(`/device-groups/${id}`, { method: 'DELETE' });

  getDeviceGroupMembers = (id: string, current = 1, pageSize = 50) =>
    this.request<Paginated<Device>>(`/device-groups/${id}/members${query({ current, pageSize })}`);

  addDeviceGroupMember = (id: string, deviceId: string) =>
    this.request<{ success: boolean }>(`/device-groups/${id}/members`, {
      method: 'POST',
      body: JSON.stringify({ device_id: deviceId }),
    });

  removeDeviceGroupMember = (id: string, deviceId: string) =>
    this.request<{ success: boolean }>(`/device-groups/${id}/members/${deviceId}`, {
      method: 'DELETE',
    });

  // Support groups --------------------------------------------------------
  getSupportGroups = (current = 1, pageSize = 50) =>
    this.request<Paginated<SupportGroup>>(`/support-groups${query({ current, pageSize })}`);

  getSupportGroup = (id: string) => this.request<SupportGroup>(`/support-groups/${id}`);

  createSupportGroup = (body: { name: string; description?: string }) =>
    this.request<SupportGroup>('/support-groups', { method: 'POST', body: JSON.stringify(body) });

  deleteSupportGroup = (id: string) =>
    this.request<{ success: boolean }>(`/support-groups/${id}`, { method: 'DELETE' });

  addTechnician = (id: string, userId: number) =>
    this.request<{ success: boolean }>(`/support-groups/${id}/technicians`, {
      method: 'POST',
      body: JSON.stringify({ user_id: userId }),
    });

  removeTechnician = (id: string, userId: number) =>
    this.request<{ success: boolean }>(`/support-groups/${id}/technicians/${userId}`, {
      method: 'DELETE',
    });

  grantDeviceGroup = (id: string, deviceGroupId: string) =>
    this.request<{ success: boolean }>(`/support-groups/${id}/device-groups`, {
      method: 'POST',
      body: JSON.stringify({ device_group_id: deviceGroupId }),
    });

  revokeDeviceGroup = (id: string, deviceGroupId: string) =>
    this.request<{ success: boolean }>(`/support-groups/${id}/device-groups/${deviceGroupId}`, {
      method: 'DELETE',
    });

  // Users -----------------------------------------------------------------
  getUsers = (params: { q?: string; active?: string; current?: number; pageSize?: number } = {}) =>
    this.request<Paginated<User>>(`/users${query({ ...params })}`);

  getUser = (id: number) => this.request<User>(`/users/${id}`);

  // The temporary password comes back exactly once, in this response. It is
  // stored nowhere and cannot be read again: the account carries Keycloak's
  // UPDATE_PASSWORD required action, so it is spent on first sign-in.
  createUser = (body: { email: string; display_name?: string; role?: string }) =>
    this.request<User & { temporary_password: string }>('/users', {
      method: 'POST',
      body: JSON.stringify(body),
    });

  deleteUser = (id: number) =>
    this.request<{
      success: boolean;
      identity_account_removed: boolean;
      passwords_rotated: number;
      rotation_in_force: string;
    }>(`/users/${id}`, { method: 'DELETE' });

  setUserActive = (id: number, active: boolean) =>
    this.request<User>(`/users/${id}`, { method: 'PATCH', body: JSON.stringify({ active }) });

  grantRole = (id: number, role: string) =>
    this.request<{ success: boolean }>(`/users/${id}/roles`, {
      method: 'POST',
      body: JSON.stringify({ role }),
    });

  revokeRole = (id: number, role: string) =>
    this.request<{ success: boolean }>(`/users/${id}/roles/${role}`, { method: 'DELETE' });

  // The sign-in account behind a user --------------------------------------
  getAccount = (id: number) => this.request<AccountStatus>(`/users/${id}/account`);

  resetPassword = (id: number) =>
    this.request<{ temporary_password: string }>(`/users/${id}/reset-password`, { method: 'POST' });

  resetMfa = (id: number) =>
    this.request<{ success: boolean }>(`/users/${id}/reset-mfa`, { method: 'POST' });

  unlockUser = (id: number) =>
    this.request<{ success: boolean }>(`/users/${id}/unlock`, { method: 'POST' });

  signOutUser = (id: number) =>
    this.request<{ success: boolean }>(`/users/${id}/sign-out`, { method: 'POST' });

  // The caller ------------------------------------------------------------
  getMe = () => this.request<Me>('/me');

  // Connections made in the browser ----------------------------------------
  createViewerSession = (deviceId: string, viewOnly: boolean) =>
    this.request<ViewerTicket>(`/devices/${deviceId}/viewer-sessions`, {
      method: 'POST',
      body: JSON.stringify({ view_only: viewOnly }),
    });

  /** Where the stream for a ticket is, on whichever origin serves the API. */
  viewerStreamUrl = (ticket: ViewerTicket) => {
    const url = new URL(ticket.stream_path, new URL(this.baseUrl, window.location.href));
    url.protocol = url.protocol === 'http:' ? 'ws:' : 'wss:';
    return url.toString();
  };

  getViewerSessions = (current = 1, pageSize = 50) =>
    this.request<Paginated<LiveSession>>(`/viewer-sessions${query({ current, pageSize })}`);

  terminateViewerSession = (id: string) =>
    this.request<{ success: boolean }>(`/viewer-sessions/${id}/terminate`, { method: 'POST' });

  setViewerSessionNote = (id: string, note: string) =>
    this.request<{ success: boolean }>(`/viewer-sessions/${id}/note`, {
      method: 'PUT',
      body: JSON.stringify({ note }),
    });

  /**
   * Answers the device's login challenge with the managed password, which never
   * leaves the server. `applied` is false while the device has yet to confirm
   * the current password, so a refusal can be explained.
   */
  getLoginProof = (id: string, salt: string, challenge: string) =>
    this.request<{ proof: string; applied: boolean }>(`/viewer-sessions/${id}/login-proof`, {
      method: 'POST',
      body: JSON.stringify({ salt, challenge }),
    });

  // Enrollment tokens -----------------------------------------------------
  getEnrollmentTokens = (customerId?: string) =>
    this.request<Paginated<EnrollmentToken>>(`/enrollment-tokens${query({ customer: customerId })}`);

  createEnrollmentToken = (body: {
    customer_id: string;
    location_id?: string;
    device_group_id?: string;
    max_uses: number;
    expires_at: string;
  }) => this.request<EnrollmentToken>('/enrollment-tokens', {
    method: 'POST',
    body: JSON.stringify(body),
  });

  revokeEnrollmentToken = (id: string) =>
    this.request<{ success: boolean }>(`/enrollment-tokens/${id}`, { method: 'DELETE' });

  // Registration by link --------------------------------------------------
  getDeviceClaim = (code: string) =>
    this.request<DeviceClaim>(`/device-claims/${encodeURIComponent(code)}`);

  approveDeviceClaim = (
    code: string,
    body: { customer_id: string; location_id?: string; device_group_id?: string },
  ) =>
    this.request<DeviceClaim>(`/device-claims/${encodeURIComponent(code)}/approve`, {
      method: 'POST',
      body: JSON.stringify(body),
    });

  denyDeviceClaim = (code: string) =>
    this.request<DeviceClaim>(`/device-claims/${encodeURIComponent(code)}/deny`, {
      method: 'POST',
    });

  // Audit -----------------------------------------------------------------
  getAuditEvents = (
    params: {
      actor?: string;
      resource?: string;
      type?: string;
      device?: string;
      from?: string;
      to?: string;
      current?: number;
      pageSize?: number;
    } = {},
  ) => this.request<Paginated<AuditEvent>>(`/audit/events${query({ ...params })}`);

  getAuditSessions = (
    params: {
      device?: string;
      user?: string;
      from?: string;
      to?: string;
      current?: number;
      pageSize?: number;
    } = {},
  ) => this.request<Paginated<Session>>(`/audit/sessions${query({ ...params })}`);

  // Monitoring and alerts --------------------------------------------------
  getDeviceConnectivity = (id: string, current = 1, pageSize = 10) =>
    this.request<Paginated<ConnectivityEvent>>(
      `/devices/${id}/connectivity${query({ current, pageSize })}`,
    );

  getConnectivityEvents = (
    params: { connectivity?: string; since?: string; current?: number; pageSize?: number } = {},
  ) => this.request<Paginated<ConnectivityEvent>>(`/monitoring/events${query({ ...params })}`);

  getDeviceObservations = (current = 1, pageSize = 25) =>
    this.request<Paginated<DeviceObservation>>(`/device-observations${query({ current, pageSize })}`);

  getNotificationTargets = () =>
    this.request<{ data: NotificationTarget[]; total: number }>('/notification-targets');

  createNotificationTarget = (body: {
    name: string;
    url: string;
    secret?: string;
    event_types: string[];
  }) =>
    this.request<{ id: string }>('/notification-targets', {
      method: 'POST',
      body: JSON.stringify(body),
    });

  updateNotificationTarget = (id: string, body: { enabled?: boolean; event_types?: string[] }) =>
    this.request<{ enabled: boolean }>(`/notification-targets/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(body),
    });

  testNotificationTarget = (id: string) =>
    this.request<{ queued: boolean }>(`/notification-targets/${id}/test`, { method: 'POST' });

  deleteNotificationTarget = (id: string) =>
    this.request<{ success: boolean }>(`/notification-targets/${id}`, { method: 'DELETE' });

  getNotificationDeliveries = (state?: string, current = 1, pageSize = 25) =>
    this.request<Paginated<NotificationDelivery>>(
      `/notification-deliveries${query({ state, current, pageSize })}`,
    );

  // Settings pushed to a device --------------------------------------------
  getDeviceStrategy = (id: string) => this.request<DeviceStrategy>(`/devices/${id}/strategy`);

  setDeviceStrategy = (id: string, options: Record<string, string>) =>
    this.request<DeviceStrategy>(`/devices/${id}/strategy`, {
      method: 'PUT',
      body: JSON.stringify({ config_options: options }),
    });

  // Reports ---------------------------------------------------------------
  getReport = (name: ReportName, params: { from?: string; to?: string } = {}) =>
    this.request<Report>(`/reports/${name}${query({ ...params })}`);

  /** The same report as a file. Fetched rather than linked to, because a link carries no token. */
  downloadReport = async (name: ReportName, params: { from?: string; to?: string } = {}) =>
    (await this.send(`/reports/${name}${query({ ...params, format: 'csv' })}`)).blob();

  /** Lets this browser into the statistics dashboards, and says where they are. */
  openStatistics = () => this.request<{ url: string }>('/statistics/session');

  // Settings --------------------------------------------------------------
  getSettings = () => this.request<Settings>('/settings');

  // API keys --------------------------------------------------------------
  getApiKeys = () => this.request<{ data: ApiKey[]; total: number }>('/api-keys');

  createApiKey = (body: { name: string; can_write: boolean; expires_in_days?: number }) =>
    this.request<{ id: string; key: string }>('/api-keys', { method: 'POST', body: JSON.stringify(body) });

  revokeApiKey = (id: string) =>
    this.request<{ success: boolean }>(`/api-keys/${id}`, { method: 'DELETE' });
}

export const apiClient = new ApiClient(API_BASE_URL);
