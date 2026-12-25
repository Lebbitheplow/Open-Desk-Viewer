/**
 * One connection to one device: the handshake, the login and the messages after.
 */
import { create, fromBinary, toBinary, type MessageInitShape } from '@bufbuild/protobuf';
import { decompress } from 'fzstd';

import { acceptIdentity, fromBase64, HandshakeError, passwordProof, type SecureChannel } from './crypto';
import type { KeyMessage, MouseMessage } from './input';
import {
  ClipboardFormat,
  ImageQuality,
  MessageSchema,
  type MiscSchema,
  OptionMessage_BoolOption as Choice,
  PermissionInfo_Permission as Permission,
  type Clipboard,
  type CursorData,
  type DisplayInfo,
  type LoginResponse,
  type Misc,
  type OptionMessageSchema,
  type PeerInfo,
  type SupportedDecodingSchema,
  type VideoFrame,
} from './message_pb';
import { describeEnd, describeRefusal, type EndReason } from './reasons';

/** The protocol version spoken here, which devices use to choose features. */
const PROTOCOL_VERSION = '1.4.9';
const SUBPROTOCOL = 'odv.viewer.v1';
/** Larger clipboards are left alone rather than copied half way. */
const MAX_CLIPBOARD = 1 << 20;

export interface Display {
  left: number;
  top: number;
  width: number;
  height: number;
  name: string;
}

export type Phase =
  | 'connecting'
  | 'authenticating'
  | 'approval'
  | 'password'
  | 'two_factor'
  | 'live'
  | 'ended';

export interface ConnectionState {
  phase: Phase;
  /** Why a password or a code is being asked for. */
  prompt?: string;
  ended?: EndReason;
  platform: string;
  displays: Display[];
  display: number;
  /** What the device currently lets this connection do. */
  canControl: boolean;
  canCopy: boolean;
  /** Something the device wants the technician to know. */
  notice?: string;
  delay?: number;
}

export interface ConnectionOptions {
  url: string;
  ticket: string;
  rustdeskId: string;
  viewOnly: boolean;
  technician: { id: string; name: string };
  decoding: MessageInitShape<typeof SupportedDecodingSchema>;
  /** The managed password's answer to a challenge, or undefined if there is none. */
  loginProof: (
    salt: string,
    challenge: string,
  ) => Promise<{ proof: string; applied: boolean } | undefined>;
  onState: (state: ConnectionState) => void;
  onVideo: (frame: VideoFrame) => void;
  onDisplay: () => void;
  onCursor: (cursor: { id: bigint; data?: CursorData }) => void;
  onCursorPosition: (x: number, y: number, display: Display) => void;
  onClipboard: (text: string) => void;
}

type Outgoing = NonNullable<MessageInitShape<typeof MessageSchema>['union']>;
type Options = MessageInitShape<typeof OptionMessageSchema>;

export class ViewerConnection {
  private readonly socket: WebSocket;
  private deviceKey?: Uint8Array;
  private channel?: SecureChannel;
  private challenge?: { salt: string; challenge: string };
  /** Whether the managed password was tried before the device had confirmed it. */
  private pendingPassword = false;
  private state: ConnectionState = {
    phase: 'connecting',
    platform: '',
    displays: [],
    display: 0,
    canControl: true,
    canCopy: true,
  };

  constructor(private readonly options: ConnectionOptions) {
    this.socket = new WebSocket(options.url, [SUBPROTOCOL, `ticket.${options.ticket}`]);
    this.socket.binaryType = 'arraybuffer';
    this.socket.onmessage = (event: MessageEvent<string | ArrayBuffer>) => {
      if (this.state.phase === 'ended') return;
      try {
        if (typeof event.data === 'string') this.onNotice(event.data);
        else this.onBinary(new Uint8Array(event.data));
      } catch (error) {
        const unverified = error instanceof HandshakeError;
        this.end(describeEnd(
          unverified ? 'identity_unverified' : 'protocol_error',
          'The device sent something this viewer does not understand.',
        ));
      }
    };
    this.socket.onclose = () => this.end(describeEnd('connection_lost'));
  }

  /** close ends the connection from this side. */
  close() {
    this.end(describeEnd('closed'));
  }

  sendMouse(message: MouseMessage) {
    if (this.controlling) this.send({ case: 'mouseEvent', value: message });
  }

  sendKey(message: KeyMessage) {
    if (this.controlling) this.send({ case: 'keyEvent', value: message });
  }

  sendClipboard(text: string) {
    if (!this.controlling || !this.state.canCopy) return;
    const content = new TextEncoder().encode(text);
    if (content.length > MAX_CLIPBOARD) return;
    this.send({ case: 'clipboard', value: { content, format: ClipboardFormat.Text } });
  }

  /** videoReceived lets the device send its next frame. */
  videoReceived() {
    this.sendMisc({ case: 'videoReceived', value: true });
  }

  refreshVideo() {
    this.sendMisc({ case: 'refreshVideo', value: true });
  }

  setQuality(imageQuality: ImageQuality) {
    this.sendMisc({ case: 'option', value: { imageQuality } });
  }

  switchDisplay(display: number) {
    if (display === this.state.display || !this.state.displays[display]) return;
    this.sendMisc({ case: 'switchDisplay', value: { display } });
    this.sendMisc({ case: 'captureDisplays', value: { set: [display] } });
    this.update({ display });
    this.options.onDisplay();
    this.refreshVideo();
  }

  dismissNotice() {
    this.update({ notice: undefined });
  }

  async submitPassword(password: string) {
    if (!this.challenge) return;
    const { salt, challenge } = this.challenge;
    this.update({ phase: 'authenticating', prompt: undefined });
    this.pendingPassword = false;
    const proof = await passwordProof(password, salt, challenge);
    this.login(proof);
  }

  /** askForApproval has the device ask whoever is sitting at it. */
  askForApproval() {
    this.update({ phase: 'approval', prompt: undefined });
    this.login(new Uint8Array());
  }

  submitCode(code: string) {
    this.update({ phase: 'authenticating', prompt: undefined });
    this.send({ case: 'auth2fa', value: { code } });
  }

  private get controlling() {
    return this.state.phase === 'live' && !this.options.viewOnly && this.state.canControl;
  }

  private update(change: Partial<ConnectionState>) {
    this.state = { ...this.state, ...change };
    this.options.onState(this.state);
  }

  private end(reason: EndReason) {
    if (this.state.phase === 'ended') return;
    this.update({ phase: 'ended', ended: reason });
    this.socket.close(1000);
  }

  private send(union: Outgoing) {
    if (this.socket.readyState !== WebSocket.OPEN) return;
    // Nothing but the handshake's own reply may leave before the channel exists.
    if (!this.channel) throw new HandshakeError('the channel is not encrypted yet');
    const plain = toBinary(MessageSchema, create(MessageSchema, { union }));
    this.socket.send(this.channel.seal(plain) as BufferSource);
  }

  private sendMisc(union: NonNullable<MessageInitShape<typeof MiscSchema>['union']>) {
    if (this.state.phase !== 'live') return;
    this.send({ case: 'misc', value: { union } });
  }

  /** Text comes from the API, never from the device. */
  private onNotice(text: string) {
    const notice = JSON.parse(text) as { type?: string; code?: string; message?: string; device_key?: string };
    if (notice.type === 'ready' && notice.device_key && !this.deviceKey) {
      this.deviceKey = fromBase64(notice.device_key);
    } else if (notice.type === 'error' || notice.type === 'ended') {
      this.end(describeEnd(notice.code ?? '', notice.message));
    }
  }

  private onBinary(data: Uint8Array) {
    if (!this.channel) {
      this.greet(data);
      return;
    }
    const plain = this.channel.open(data);
    if (plain.length === 0) return;
    const { union } = fromBinary(MessageSchema, plain);
    switch (union.case) {
      case 'hash':
        this.challenge = { salt: union.value.salt, challenge: union.value.challenge };
        void this.loginWithManagedPassword();
        break;
      case 'loginResponse':
        this.onLoginResponse(union.value);
        break;
      case 'peerInfo':
        this.update(this.displaysFrom(union.value));
        break;
      case 'testDelay':
        // Answered as it came: the device times the round trip.
        if (!union.value.fromClient) {
          this.send(union);
          this.update({ delay: union.value.lastDelay });
        }
        break;
      case 'videoFrame':
        if (this.state.phase !== 'live') break;
        // A frame of the display just left still has to be acknowledged.
        if (union.value.display === this.state.display) this.options.onVideo(union.value);
        else this.videoReceived();
        break;
      case 'cursorData':
        this.options.onCursor({ id: union.value.id, data: union.value });
        break;
      case 'cursorId':
        this.options.onCursor({ id: union.value });
        break;
      case 'cursorPosition': {
        const display = this.state.displays[this.state.display];
        if (display) this.options.onCursorPosition(union.value.x, union.value.y, display);
        break;
      }
      case 'clipboard':
        this.onClipboard([union.value]);
        break;
      case 'multiClipboards':
        this.onClipboard(union.value.clipboards);
        break;
      case 'messageBox':
        this.update({ notice: union.value.text || union.value.title });
        break;
      case 'misc':
        this.onMisc(union.value);
        break;
    }
  }

  private greet(data: Uint8Array) {
    const { union } = fromBinary(MessageSchema, data);
    if (union.case !== 'signedId' || !this.deviceKey) {
      throw new HandshakeError('the device did not identify itself');
    }
    const { reply, channel } = acceptIdentity(union.value.id, this.deviceKey, this.options.rustdeskId);
    const message = create(MessageSchema, { union: { case: 'publicKey', value: reply } });
    this.socket.send(toBinary(MessageSchema, message) as BufferSource);
    this.channel = channel;
    this.update({ phase: 'authenticating' });
  }

  private async loginWithManagedPassword() {
    if (!this.challenge) return;
    const { salt, challenge } = this.challenge;
    try {
      const answer = await this.options.loginProof(salt, challenge);
      if (this.state.phase === 'ended') return;
      if (!answer) {
        this.update({
          phase: 'password',
          prompt: 'The portal does not hold a password for this device yet.',
        });
        return;
      }
      this.pendingPassword = !answer.applied;
      this.login(fromBase64(answer.proof));
    } catch (error) {
      this.update({
        phase: 'password',
        prompt: error instanceof Error ? error.message : 'The portal could not sign in to the device.',
      });
    }
  }

  private login(password: Uint8Array) {
    const { rustdeskId, technician, viewOnly, decoding } = this.options;
    const option: Options = {
      imageQuality: ImageQuality.Balanced,
      customFps: 30,
      disableAudio: Choice.Yes,
      supportedDecoding: decoding,
      disableKeyboard: viewOnly ? Choice.Yes : Choice.No,
      disableClipboard: viewOnly ? Choice.Yes : Choice.No,
      showRemoteCursor: viewOnly ? Choice.Yes : Choice.No,
    };
    this.send({
      case: 'loginRequest',
      value: {
        username: rustdeskId,
        password,
        myId: technician.id,
        myName: technician.name,
        option,
        videoAckRequired: true,
        sessionId: crypto.getRandomValues(new BigUint64Array(1))[0],
        version: PROTOCOL_VERSION,
        myPlatform: 'Web',
      },
    });
  }

  private onLoginResponse({ union }: LoginResponse) {
    if (union.case === 'peerInfo') {
      this.update({
        phase: 'live',
        prompt: undefined,
        platform: union.value.platform,
        display: union.value.currentDisplay,
        ...this.displaysFrom(union.value),
      });
      return;
    }
    if (union.case !== 'error') return;
    switch (union.value) {
      case 'No Password Access':
        this.update({ phase: 'approval' });
        break;
      case 'Empty Password':
        this.update({ phase: 'password', prompt: 'The device needs a password.' });
        break;
      case 'Wrong Password':
        this.update({
          phase: 'password',
          prompt: this.pendingPassword
            ? 'The device has not picked up its current password yet. It checks in about every 15 seconds, so try again shortly.'
            : 'The device did not accept the password.',
        });
        break;
      case '2FA Required':
        this.update({ phase: 'two_factor', prompt: undefined });
        break;
      case 'Wrong 2FA Code':
        this.update({ phase: 'two_factor', prompt: 'That code was not accepted.' });
        break;
      default:
        this.end({ code: 'device_refused', message: describeRefusal(union.value) });
    }
  }

  private displaysFrom(peer: PeerInfo): Partial<ConnectionState> {
    const displays = peer.displays.map(toDisplay);
    return displays.length > 0 ? { displays } : {};
  }

  private onMisc({ union }: Misc) {
    switch (union.case) {
      case 'switchDisplay': {
        const { display, x, y, width, height } = union.value;
        const displays = [...this.state.displays];
        if (width > 0 && height > 0) {
          const name = displays[display]?.name ?? '';
          displays[display] = { name, left: x, top: y, width, height };
        }
        const moved = display !== this.state.display;
        this.update({ displays, display });
        if (moved) this.options.onDisplay();
        break;
      }
      case 'permissionInfo': {
        const { permission, enabled } = union.value;
        if (permission === Permission.Keyboard) this.update({ canControl: enabled });
        if (permission === Permission.Clipboard) this.update({ canCopy: enabled });
        break;
      }
      case 'closeReason':
        this.end(describeEnd('device_closed', union.value));
        break;
      case 'uac':
      case 'foregroundWindowElevated':
        this.update({
          notice: union.value
            ? 'Windows is showing an administrator prompt that this device cannot share. Someone at the device has to answer it, or the client has to be installed as a service.'
            : undefined,
        });
        break;
    }
  }

  private onClipboard(items: Clipboard[]) {
    if (this.options.viewOnly) return;
    const text = items.find((item) => item.format === ClipboardFormat.Text);
    if (!text || text.content.length > MAX_CLIPBOARD) return;
    const content = text.compress ? decompress(text.content) : text.content;
    this.options.onClipboard(new TextDecoder().decode(content));
  }
}

function toDisplay(info: DisplayInfo): Display {
  return { left: info.x, top: info.y, width: info.width, height: info.height, name: info.name };
}
