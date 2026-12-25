/** Why a connection is not open, in words a technician can act on. */
export interface EndReason {
  code: string;
  message: string;
}

const messages: Record<string, string> = {
  closed: 'The connection was closed.',
  connection_lost: 'The connection was lost.',
  device_closed: 'The device ended the connection, or lost its network.',
  terminated: 'An administrator ended this connection.',
  not_allowed: 'You do not have access to this device, or it has been disabled.',
  signed_out: 'You have been signed out. Go back to the device list to sign in again.',
  access_revoked: 'You no longer have access to this device.',
  time_limit: 'The connection reached the longest a session may last. Connect again to continue.',
  authorisation_unavailable:
    'The portal could not confirm that you still have access, so it ended the connection.',
  identity_unverified:
    'The device could not prove its identity, so nothing was sent to it. If it was reinstalled, enrol it again.',
  device_offline: 'The device is offline. It has to be switched on and connected to the internet.',
  device_timeout: 'The device did not answer. It may be asleep, or have just gone offline.',
  unsupported_browser:
    'This browser cannot show the remote screen. Use a current version of Chrome, Edge, Firefox or Safari.',
};

/** describeEnd prefers our own wording, then whatever the API said. */
export function describeEnd(code: string, fallback?: string): EndReason {
  return { code, message: messages[code] ?? fallback ?? 'The connection could not be opened.' };
}

/** Login refusals that end the attempt. The rest lead to a prompt. */
const refusals: Record<string, string> = {
  Offline: 'The device is offline.',
  'Desktop session not ready':
    'Nobody is signed in on the device, and it does not allow remote access to its sign-in screen.',
  'Desktop env is not inited': 'The device has no desktop session to show.',
  'Desktop none': 'The device has no desktop installed, so there is no screen to show.',
  'Desktop xorg not found': 'The device has no Xorg server, so there is no screen to show.',
  'Desktop xsession failed': 'The device could not start a desktop session.',
  'Desktop session another user login': 'Another user is signed in on the device.',
  'Wayland login screen is not supported':
    'The device is at a Wayland sign-in screen, which cannot be shared. Someone has to sign in there first.',
};

export function describeRefusal(error: string): string {
  // Some carry a detail after the part that matters.
  const known = Object.keys(refusals).find((prefix) => error.startsWith(prefix));
  return known ? refusals[known] : `The device refused the connection: ${error}`;
}
