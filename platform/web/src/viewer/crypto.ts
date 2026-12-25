/**
 * The browser's half of the device's encrypted channel.
 *
 * Everything after the handshake is sealed between this tab and the device. The
 * API carries the bytes and holds no key to them, which is why the handshake
 * here refuses to continue without a device identity it can check: the point of
 * the encryption would be lost if whoever is in the middle could supply the key.
 */
import { create, fromBinary } from '@bufbuild/protobuf';
import nacl from 'tweetnacl';

import { IdPkSchema, PublicKeySchema, type PublicKey } from './message_pb';

export class HandshakeError extends Error {}

/** SecureChannel numbers each message, so none can be replayed or dropped unseen. */
export class SecureChannel {
  private sent = 0;
  private received = 0;

  constructor(private readonly key: Uint8Array) {}

  seal(plain: Uint8Array): Uint8Array {
    this.sent += 1;
    return nacl.secretbox(plain, nonce(this.sent), this.key);
  }

  open(sealed: Uint8Array): Uint8Array {
    // The device leaves its one byte keep-alives unsealed and uncounted.
    if (sealed.length <= 1) return sealed;
    this.received += 1;
    const plain = nacl.secretbox.open(sealed, nonce(this.received), this.key);
    if (!plain) throw new HandshakeError('a message from the device could not be decrypted');
    return plain;
  }
}

/** The message number, little-endian, in the first eight bytes of the nonce. */
function nonce(sequence: number): Uint8Array {
  const bytes = new Uint8Array(nacl.secretbox.nonceLength);
  const view = new DataView(bytes.buffer);
  view.setUint32(0, sequence >>> 0, true);
  view.setUint32(4, Math.floor(sequence / 2 ** 32), true);
  return bytes;
}

/**
 * acceptIdentity checks the device's signed greeting and agrees a session key.
 *
 * deviceKey is the key the rendezvous server vouches for. The greeting must be
 * signed by it and must name the device that was asked for, so another enrolled
 * device cannot answer in its place.
 */
export function acceptIdentity(
  signedId: Uint8Array,
  deviceKey: Uint8Array,
  expectedId: string,
): { reply: PublicKey; channel: SecureChannel } {
  if (deviceKey.length !== nacl.sign.publicKeyLength) {
    throw new HandshakeError('the device key is malformed');
  }
  const opened = nacl.sign.open(signedId, deviceKey);
  if (!opened) throw new HandshakeError('the device could not prove its identity');

  const identity = fromBinary(IdPkSchema, opened);
  if (identity.id !== expectedId) {
    throw new HandshakeError('a different device answered');
  }
  if (identity.pk.length !== nacl.box.publicKeyLength) {
    throw new HandshakeError('the device offered a malformed key');
  }

  const ours = nacl.box.keyPair();
  const sessionKey = nacl.randomBytes(nacl.secretbox.keyLength);
  // The nonce is fixed by the protocol. It is safe because the key pair is
  // generated here and used for this one message.
  const sealed = nacl.box(
    sessionKey,
    new Uint8Array(nacl.box.nonceLength),
    identity.pk,
    ours.secretKey,
  );
  return {
    reply: create(PublicKeySchema, { asymmetricValue: ours.publicKey, symmetricValue: sealed }),
    channel: new SecureChannel(sessionKey),
  };
}

/** passwordProof answers a login challenge without sending the password. */
export async function passwordProof(
  password: string,
  salt: string,
  challenge: string,
): Promise<Uint8Array> {
  const encoder = new TextEncoder();
  const inner = await sha256(encoder.encode(password + salt));
  const suffix = encoder.encode(challenge);
  const outer = new Uint8Array(inner.length + suffix.length);
  outer.set(inner);
  outer.set(suffix, inner.length);
  return sha256(outer);
}

async function sha256(data: Uint8Array): Promise<Uint8Array> {
  return new Uint8Array(await crypto.subtle.digest('SHA-256', data as BufferSource));
}

export function fromBase64(value: string): Uint8Array {
  return Uint8Array.from(atob(value), (character) => character.charCodeAt(0));
}
