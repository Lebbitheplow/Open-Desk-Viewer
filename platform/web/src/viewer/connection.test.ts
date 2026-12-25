import { beforeEach, describe, expect, it, vi } from 'vitest';
import nacl from 'tweetnacl';

import { ViewerConnection, type ConnectionOptions, type ConnectionState } from './connection';
import { passwordProof } from './crypto';
import { keyMessage, typeText } from './input';
import { ControlKey, OptionMessage_BoolOption as Choice, PermissionInfo_Permission } from './message_pb';
import { FakeSocket, TestDevice, type DeviceMessage } from '../test/device';

const ID = '123456789';
const hash: DeviceMessage = { case: 'hash', value: { salt: 'salt', challenge: 'challenge' } };
const display = { x: 0, y: 0, width: 1920, height: 1080, name: 'main', online: true };
const peer: DeviceMessage = {
  case: 'loginResponse',
  value: {
    union: {
      case: 'peerInfo',
      value: { platform: 'Windows', displays: [display, { ...display, x: 1920 }] },
    },
  },
};

let states: ConnectionState[];

function open(overrides: Partial<ConnectionOptions> = {}) {
  states = [];
  const options: ConnectionOptions = {
    url: 'wss://portal.example/stream',
    ticket: 'secret-ticket',
    rustdeskId: ID,
    viewOnly: false,
    technician: { id: 'portal-7', name: 'Tech One' },
    decoding: { abilityVp9: 1 },
    loginProof: vi.fn().mockResolvedValue({ proof: btoa('proof'), applied: true }),
    onState: (state) => states.push(state),
    onVideo: vi.fn(),
    onDisplay: vi.fn(),
    onCursor: vi.fn(),
    onCursorPosition: vi.fn(),
    onClipboard: vi.fn(),
    ...overrides,
  };
  const connection = new ViewerConnection(options);
  return { connection, options, device: new TestDevice(FakeSocket.last, ID) };
}

const latest = () => states[states.length - 1];
const refuse = (error: string): DeviceMessage => ({
  case: 'loginResponse',
  value: { union: { case: 'error', value: error } },
});

/** Takes a connection as far as the screen. */
async function openLive(overrides: Partial<ConnectionOptions> = {}) {
  const opened = open(overrides);
  opened.device.ready();
  opened.device.greet();
  opened.device.accept();
  opened.device.say(hash);
  await vi.waitFor(() => expect(opened.device.socket.sent.length).toBe(2));
  const [login] = opened.device.heard();
  opened.device.say(peer);
  return { ...opened, login };
}

beforeEach(() => {
  vi.stubGlobal('WebSocket', FakeSocket);
});

describe('opening a connection', () => {
  it('presents the ticket as a subprotocol, so it stays out of the address', () => {
    const { device } = open();
    expect(device.socket.url).not.toContain('secret-ticket');
    expect(device.socket.protocols).toEqual(['odv.viewer.v1', 'ticket.secret-ticket']);
  });

  it('signs in with the managed password and shows the screen', async () => {
    const { login, options } = await openLive();

    expect(options.loginProof).toHaveBeenCalledWith('salt', 'challenge');
    expect(login.case).toBe('loginRequest');
    if (login.case !== 'loginRequest') return;
    expect(login.value.username).toBe(ID);
    expect(new TextDecoder().decode(login.value.password)).toBe('proof');
    expect(login.value.myName).toBe('Tech One');
    expect(latest()).toMatchObject({ phase: 'live', platform: 'Windows', display: 0 });
    expect(latest().displays).toHaveLength(2);
  });

  it.each([
    ['is signed by another key', (d: TestDevice) => d.ready(nacl.sign.keyPair().publicKey), ID],
    ['names another device', (d: TestDevice) => d.ready(), '987654321'],
    ['arrives before the server vouches for a key', () => undefined, ID],
  ])('sends nothing to a device whose greeting %s', (_, ready, id) => {
    const { device } = open();
    ready(device);
    device.greet(id);

    expect(device.socket.sent).toHaveLength(0);
    expect(latest()).toMatchObject({ phase: 'ended', ended: { code: 'identity_unverified' } });
  });

  it('ends when a message has been altered on the way', async () => {
    const { device } = await openLive();
    device.socket.onmessage?.({ data: new Uint8Array(64).buffer });
    expect(latest()).toMatchObject({ phase: 'ended', ended: { code: 'identity_unverified' } });
  });

  it('says why the API could not reach the device', () => {
    const { device } = open();
    device.notice({ type: 'error', code: 'device_offline', message: 'offline' });
    expect(latest().ended?.message).toContain('switched on');
  });
});

describe('signing in without the managed password', () => {
  it('asks for the password when the portal holds none, and never sends it', async () => {
    const { connection, device } = open({ loginProof: vi.fn().mockResolvedValue(undefined) });
    device.ready();
    device.greet();
    device.accept();
    device.say(hash);
    await vi.waitFor(() => expect(latest().phase).toBe('password'));
    expect(device.heard()).toHaveLength(0);

    await connection.submitPassword('hunter2');
    const [login] = device.heard();
    expect(login.case === 'loginRequest' && login.value.password).toEqual(
      await passwordProof('hunter2', 'salt', 'challenge'),
    );
  });

  it('explains a refusal that is only a rotation still on its way', async () => {
    const { device } = open({
      loginProof: vi.fn().mockResolvedValue({ proof: btoa('proof'), applied: false }),
    });
    device.ready();
    device.greet();
    device.accept();
    device.say(hash);
    await vi.waitFor(() => expect(device.socket.sent.length).toBe(2));
    device.say(refuse('Wrong Password'));
    expect(latest()).toMatchObject({ phase: 'password' });
    expect(latest().prompt).toContain('not picked up');
  });

  it.each([
    ['No Password Access', 'approval'],
    ['2FA Required', 'two_factor'],
    ['Connection not allowed', 'ended'],
  ])('answers %s with %s', async (error, phase) => {
    const { device } = open();
    device.ready();
    device.greet();
    device.accept();
    device.say(hash);
    await vi.waitFor(() => expect(device.socket.sent.length).toBe(2));
    device.say(refuse(error));
    expect(latest().phase).toBe(phase);
  });
});

describe('a live connection', () => {
  it('sends input', async () => {
    const { connection, device } = await openLive();
    connection.sendKey(typeText('a'));
    const [message] = device.heard();
    expect(message).toMatchObject({ case: 'keyEvent', value: { union: { case: 'seq', value: 'a' } } });
  });

  it('sends no input when it is only viewing, and tells the device so', async () => {
    const { connection, device, login } = await openLive({ viewOnly: true });
    expect(login.case === 'loginRequest' && login.value.option?.disableKeyboard).toBe(Choice.Yes);
    connection.sendKey(typeText('a'));
    connection.sendClipboard('text');
    expect(device.heard()).toHaveLength(0);
  });

  it('stops sending input when the device withdraws control', async () => {
    const { connection, device } = await openLive();
    device.say({
      case: 'misc',
      value: {
        union: {
          case: 'permissionInfo',
          value: { permission: PermissionInfo_Permission.Keyboard, enabled: false },
        },
      },
    });
    connection.sendKey(typeText('a'));
    expect(device.heard()).toHaveLength(0);
    expect(latest().canControl).toBe(false);
  });

  it('answers the device timing the round trip', async () => {
    const { device } = await openLive();
    device.say({ case: 'testDelay', value: { time: 42n, lastDelay: 17 } });
    expect(device.heard()[0]).toMatchObject({ case: 'testDelay', value: { time: 42n } });
    expect(latest().delay).toBe(17);
  });

  it('changes display, and acknowledges a frame of the one it left', async () => {
    const { connection, device, options } = await openLive();
    connection.switchDisplay(1);
    expect(device.heard().map((m) => m.case === 'misc' && m.value.union.case)).toEqual([
      'switchDisplay',
      'captureDisplays',
      'refreshVideo',
    ]);
    device.say({ case: 'videoFrame', value: { display: 0 } });
    expect(options.onVideo).not.toHaveBeenCalled();
    expect(device.heard()).toMatchObject([{ value: { union: { case: 'videoReceived' } } }]);
    device.say({ case: 'videoFrame', value: { display: 1 } });
    expect(options.onVideo).toHaveBeenCalledTimes(1);
  });

  it('passes on text copied at the device', async () => {
    const { device, options } = await openLive();
    device.say({ case: 'clipboard', value: { content: new TextEncoder().encode('copied') } });
    expect(options.onClipboard).toHaveBeenCalledWith('copied');
  });

  it.each([
    ['terminated', 'administrator ended'],
    ['access_revoked', 'no longer have access'],
  ])('says so when it is ended as %s', async (code, message) => {
    const { connection, device } = await openLive();
    device.notice({ type: 'ended', code });
    expect(latest().ended?.message).toContain(message);
    const sent = device.socket.sent.length;
    connection.sendKey(typeText('a'));
    expect(device.socket.sent).toHaveLength(sent);
  });
});

describe('keys', () => {
  const press = (key: string, held: Partial<Parameters<typeof keyMessage>[0]> = {}) =>
    keyMessage({ key, ctrlKey: false, altKey: false, shiftKey: false, metaKey: false, ...held });

  it('types characters as text, whatever the keyboard layouts', () => {
    expect(press('é')?.union).toEqual({ case: 'seq', value: 'é' });
    expect(press('A', { shiftKey: true })?.union).toEqual({ case: 'seq', value: 'A' });
    expect(press('@', { ctrlKey: true, altKey: true, altGraph: true })?.union).toEqual({
      case: 'seq',
      value: '@',
    });
  });

  it('sends shortcuts as keys with their modifiers', () => {
    expect(press('c', { ctrlKey: true })).toMatchObject({
      press: true,
      modifiers: [ControlKey.Control],
      union: { case: 'chr', value: 99 },
    });
    expect(press('Tab', { altKey: true })).toMatchObject({
      modifiers: [ControlKey.Alt],
      union: { case: 'controlKey', value: ControlKey.Tab },
    });
  });

  it('leaves modifiers and dead keys to the browser', () => {
    expect(press('Shift', { shiftKey: true })).toBeUndefined();
    expect(press('Dead')).toBeUndefined();
  });
});
