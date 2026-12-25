/**
 * The device's half of the protocol, for tests: a socket that answers the way
 * src/server/connection.rs does.
 */
import { create, fromBinary, toBinary, type MessageInitShape } from '@bufbuild/protobuf';
import nacl from 'tweetnacl';

import { SecureChannel } from '../viewer/crypto';
import { IdPkSchema, MessageSchema, type Message } from '../viewer/message_pb';

export type DeviceMessage = NonNullable<MessageInitShape<typeof MessageSchema>['union']>;

export class FakeSocket {
  static readonly OPEN = 1;
  static last: FakeSocket;

  readyState = 1;
  binaryType = '';
  onmessage?: (event: { data: string | ArrayBuffer }) => void;
  onclose?: () => void;
  sent: Uint8Array[] = [];

  constructor(
    readonly url: string,
    readonly protocols: string[],
  ) {
    FakeSocket.last = this;
  }

  send(data: Uint8Array) {
    this.sent.push(data);
  }

  close() {
    this.readyState = 3;
  }
}

export class TestDevice {
  readonly identity = nacl.sign.keyPair();
  private readonly ephemeral = nacl.box.keyPair();
  private channel?: SecureChannel;
  private read = 0;

  constructor(
    readonly socket: FakeSocket,
    readonly id: string,
  ) {}

  notice(value: object) {
    this.socket.onmessage?.({ data: JSON.stringify(value) });
  }

  ready(key = this.identity.publicKey) {
    this.notice({ type: 'ready', device_key: btoa(String.fromCharCode(...key)) });
  }

  /** The signed greeting every connection starts with. */
  greet(id = this.id) {
    const idPk = toBinary(IdPkSchema, create(IdPkSchema, { id, pk: this.ephemeral.publicKey }));
    this.deliver(
      this.encode({ case: 'signedId', value: { id: nacl.sign(idPk, this.identity.secretKey) } }),
    );
  }

  /** Opens the session key the viewer replied with. */
  accept() {
    const { union } = fromBinary(MessageSchema, this.socket.sent[this.read++]);
    if (union.case !== 'publicKey') throw new Error(`expected a public key, got ${union.case}`);
    const key = nacl.box.open(
      union.value.symmetricValue,
      new Uint8Array(24),
      union.value.asymmetricValue,
      this.ephemeral.secretKey,
    );
    if (!key) throw new Error('the session key did not open');
    this.channel = new SecureChannel(key);
  }

  say(union: DeviceMessage) {
    if (!this.channel) throw new Error('not connected');
    this.deliver(this.channel.seal(this.encode(union)));
  }

  /** Everything the viewer sent since the last call. */
  heard(): Message['union'][] {
    const messages: Message['union'][] = [];
    while (this.read < this.socket.sent.length) {
      if (!this.channel) throw new Error('not connected');
      messages.push(fromBinary(MessageSchema, this.channel.open(this.socket.sent[this.read++])).union);
    }
    return messages;
  }

  private encode(union: DeviceMessage) {
    return toBinary(MessageSchema, create(MessageSchema, { union }));
  }

  private deliver(data: Uint8Array) {
    this.socket.onmessage?.({ data: data.slice().buffer });
  }
}
