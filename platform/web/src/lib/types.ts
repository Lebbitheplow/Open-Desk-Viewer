// The shapes /api/v1 returns.
//
// These mirror internal/apiv1's Go structs. openapi.yaml carries the same
// surface and is the written contract; this file is what the pages compile
// against.

export interface Paginated<T> {
  total: number;
  current: number;
  pageSize: number;
  totalPages: number;
  data: T[];
}

export interface Device {
  id: string;
  rustdesk_id: string;
  name: string;
  hostname?: string;
  os?: string;
  state: string;
  connectivity: string;
  last_seen_at?: string;
  customer_id?: string;
  customer_name?: string;
  customer_code?: string;
  contact_name?: string;
  contact_email?: string;
  contact_phone?: string;
  customer_address?: string;
  location_id?: string;
  location_name?: string;
  location_address?: string;
  client_version?: string;
  serial_number?: string;
  readiness?: Readiness;
  created_at: string;
  updated_at: string;
}

export type Grant = 'accessibility' | 'battery_exempt' | 'overlay';

/**
 * Whether a device can be worked on with nobody holding it, as the device last
 * reported. Absent from devices that do not report it, such as desktops.
 */
export interface Readiness {
  ready: boolean;
  missing: Grant[];
  notifications: boolean;
  projection: boolean;
  locked: boolean;
  capture_mode: '' | 'projection' | 'screenshot';
  manufacturer: string;
  model: string;
  os_version: string;
  changed_at: string;
}

export interface GroupSummary {
  id: string;
  name: string;
}

export interface Sysinfo {
  cpu?: string;
  memory?: string;
  disk?: string;
  network?: string[];
  software?: string[];
  collected_at: string;
}

export interface DeviceDetail extends Device {
  groups: GroupSummary[];
  sysinfo?: Sysinfo;
}

/**
 * The platform-managed connection password for one device.
 *
 * `applied` is the field that keeps the screen honest. A rotation changes the
 * platform's copy at once and reaches the device on its next heartbeat, so
 * until the device confirms the version the machine is still accepting the
 * previous password.
 */
export interface DevicePassword {
  password: string;
  version: number;
  applied_version: number | null;
  applied: boolean;
  applied_at: string | null;
  rotated_at: string;
  delivered_at_heartbeat: boolean;
}

export interface Customer {
  id: string;
  code: string;
  name: string;
  external_id?: string;
  description?: string;
  contact_name?: string;
  contact_email?: string;
  contact_phone?: string;
  address?: string;
  device_count: number;
  created_at: string;
  updated_at: string;
}

export interface Location {
  id: string;
  customer_id: string;
  name: string;
  external_id?: string;
  address?: string;
  created_at: string;
  updated_at: string;
}

export interface DeviceGroup {
  id: string;
  name: string;
  parent_id?: string;
  member_count: number;
  created_at: string;
  updated_at: string;
}

export interface Technician {
  id: number;
  email: string;
  display_name: string;
  active: boolean;
}

export interface SupportGroup {
  id: string;
  name: string;
  description?: string;
  technicians?: Technician[];
  device_groups?: GroupSummary[];
  member_count: number;
  created_at: string;
  updated_at: string;
}

export interface User {
  id: number;
  keycloak_subject: string;
  email: string;
  display_name: string;
  active: boolean;
  roles: string[];
  support_groups?: GroupSummary[];
  last_login?: string;
  created_at: string;
}

export interface Session {
  id: string;
  device_id?: string;
  device_name?: string;
  user_id?: number;
  user_email?: string;
  start_time: string;
  end_time?: string;
  duration_seconds?: number;
  status: string;
  connected_from?: string;
  note: string;
}

/** A credential for a script. The value itself is only in the answer that created it. */
export interface ApiKey {
  id: string;
  name: string;
  prefix: string;
  can_write: boolean;
  /** Whose rights it uses. */
  created_by: string;
  created_at: string;
  expires_at: string | null;
  last_used_at: string | null;
  last_used_ip: string | null;
  revoked_at: string | null;
  /** False when it would be refused now, for whichever reason. */
  working: boolean;
}

export interface AuditEvent {
  id: string;
  event_type: string;
  user_id?: number;
  user_email?: string;
  device_id?: string;
  device_name?: string;
  customer_id?: string;
  customer_name?: string;
  support_group_id?: string;
  description?: string;
  metadata?: Record<string, unknown>;
  created_at: string;
}

export interface Stats {
  total_devices: number;
  discovered_devices: number;
  active_devices: number;
  stale_devices: number;
  offline_devices: number;
  online_now: number;
  setup_incomplete: number;
  total_customers: number;
  total_technicians: number;
  connections_24h: number;
}

export interface Dashboard {
  stats: Stats;
  recent_connections: Session[];
}

export interface Settings {
  address_book_max_peers: number;
  audit_retention_days: number;
  device_stale_after_seconds: number;
  device_offline_after_seconds: number;
  editable: boolean;
  /** Where to get the app, or empty. */
  client_download_url: string;
  /** Whether this deployment runs the statistics dashboards. */
  statistics: boolean;
  /** Every event a webhook target can subscribe to. */
  notification_events: string[];
  /**
   * Every role this deployment has, read from the roles table.
   *
   * The user screen used to hardcode ['Administrator', 'Manager', 'Technician'].
   * "Manager" is not a role that exists -- the seeded one is "Support Manager" --
   * so granting it always failed, and "Read Only" could not be granted at all
   * because it was never offered.
   */
  roles: string[];
  /** The signed-in user's own roles, so the portal can hide what would 403. */
  caller_roles: string[];
}

export interface EnrollmentToken {
  id: string;
  prefix: string;
  token?: string;
  customer_id: string;
  max_uses: number;
  uses: number;
  expires_at: string;
  created_at: string;
  revoked_at?: string;
}

/**
 * A device waiting to be registered by link. Everything describing the device
 * is what the device said about itself, so it is shown to help the approver
 * recognise it, not as proof of identity.
 */
export interface DeviceClaim {
  id: string;
  code: string;
  status: 'pending' | 'approved' | 'denied' | 'consumed' | 'expired';
  rustdesk_id: string;
  hostname: string;
  os: string;
  serial: string;
  client_ip: string;
  expires_at: string;
  created_at: string;
}

export interface DeviceQuery {
  q?: string;
  state?: string;
  connectivity?: string;
  setup?: string;
  customer?: string;
  group?: string;
  sort?: 'name' | 'online';
  current?: number;
  pageSize?: number;
}

/** What a customer record can be created or changed with. */
export interface CustomerInput {
  code: string;
  name: string;
  external_id?: string;
  description?: string;
  contact_name?: string;
  contact_email?: string;
  contact_phone?: string;
  address?: string;
}

/**
 * The signed-in caller. The permissions decide which controls are drawn and
 * nothing else: every endpoint makes its own decision.
 */
export interface Me {
  id: number;
  email: string;
  display_name: string;
  roles: string[];
  permissions: {
    administer: boolean;
    manage_administrators: boolean;
    view_fleet: boolean;
    connect: boolean;
  };
}

/** The sign-in account behind a portal user, as the identity provider has it. */
export interface AccountStatus {
  enabled: boolean;
  mfa_enabled: boolean;
  mfa_pending: boolean;
  password_change_pending: boolean;
  locked_out: boolean;
}

/** One browser connection, ready to open. The ticket works once, for a minute. */
export interface ViewerTicket {
  id: string;
  ticket: string;
  ticket_expires_at: string;
  stream_path: string;
  rustdesk_id: string;
  device_name: string;
  device_os?: string;
  customer_name?: string;
  view_only: boolean;
}

/** A browser connection that is open now. */
export interface LiveSession {
  id: string;
  device_id: string;
  device_name: string;
  customer_name?: string;
  /** Absent for a session made with the RustDesk client: nobody signed in to the portal for it. */
  user_id?: number;
  user_name?: string;
  user_email?: string;
  /** The device's own number for a session made with the RustDesk client. */
  conn_id?: number;
  view_only: boolean;
  started_at: string;
  connected_from?: string;
  ending: boolean;
}

/** One change of a device's connectivity, and how long the state before it lasted. */
export interface ConnectivityEvent {
  id: number;
  device_id: string;
  device_name: string;
  connectivity: string;
  previous_duration_seconds: number | null;
  occurred_at: string;
}

export interface NotificationTarget {
  id: string;
  name: string;
  url: string;
  has_secret: boolean;
  /** Empty means every event. */
  event_types: string[];
  enabled: boolean;
  last_success_at: string | null;
  last_failure_at: string | null;
  last_failure_reason: string | null;
  consecutive_failures: number;
  created_at: string;
}

export interface NotificationDelivery {
  id: number;
  target: string;
  event_type: string;
  attempts: number;
  next_attempt_at: string;
  delivered_at: string | null;
  abandoned_at: string | null;
  last_error: string | null;
  created_at: string;
}

/** An id that reported in without being enrolled. */
export interface DeviceObservation {
  rustdesk_id: string;
  device_uuid: string | null;
  client_ip: string | null;
  first_seen_at: string;
  last_seen_at: string;
  sightings: number;
}

/** Settings pushed to a device at its next check-in. */
export interface DeviceStrategy {
  config_options: Record<string, string>;
  modified_at: number;
}

export type ReportName = 'device-inventory' | 'session-history' | 'access-review';

export interface Report {
  report: string;
  generated_at: string;
  columns: string[];
  total: number;
  data: Record<string, string | number | boolean | null>[];
}
