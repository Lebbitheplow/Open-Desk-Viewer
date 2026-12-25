/**
 * Decodes the device's video with the browser's own decoder and paints it.
 */
import { create, type MessageInitShape } from '@bufbuild/protobuf';

import { SupportedDecodingSchema, type EncodedVideoFrame, type VideoFrame as WireFrame } from './message_pb';

type Codec = 'vp9s' | 'vp8s' | 'av1s' | 'h264s';

const codecStrings: Record<Codec, string> = {
  vp9s: 'vp09.00.51.08',
  vp8s: 'vp8',
  av1s: 'av01.0.13M.08',
  h264s: 'avc1.640033',
};

/** How many frames may wait for the decoder before the device is held back. */
const MAX_QUEUED = 3;

function configFor(codec: Codec): VideoDecoderConfig {
  return {
    codec: codecStrings[codec],
    optimizeForLatency: true,
    // The device converts its screen with BT.601 and does not say so in the
    // stream. Left to guess, a browser assumes BT.709 above standard definition
    // and every colour is slightly wrong.
    colorSpace: { matrix: 'smpte170m', primaries: 'bt709', transfer: 'bt709', fullRange: false },
  };
}

/** probeDecoding reports what this browser can decode, or undefined for nothing. */
export async function probeDecoding(): Promise<
  MessageInitShape<typeof SupportedDecodingSchema> | undefined
> {
  if (typeof VideoDecoder === 'undefined') return undefined;
  const can = async (codec: Codec) => {
    try {
      return (await VideoDecoder.isConfigSupported(configFor(codec))).supported ? 1 : 0;
    } catch {
      return 0;
    }
  };
  const [vp9, vp8, av1, h264] = await Promise.all([can('vp9s'), can('vp8s'), can('av1s'), can('h264s')]);
  // Every device can send VP9, and falls back to it whatever it is told.
  if (!vp9) return undefined;
  return create(SupportedDecodingSchema, {
    abilityVp9: vp9,
    abilityVp8: vp8,
    abilityAv1: av1,
    abilityH264: h264,
  });
}

export interface VideoPlayerEvents {
  /** The device may send its next frame. */
  ready: () => void;
  /** Decoding has to start again from a complete picture. */
  needKeyframe: () => void;
}

export class VideoPlayer {
  private decoder?: VideoDecoder;
  private codec?: Codec;
  private waitingForKey = true;
  private held = 0;
  private sequence = 0;
  private closed = false;

  constructor(
    private readonly canvas: HTMLCanvasElement,
    private readonly events: VideoPlayerEvents,
  ) {}

  push(frame: WireFrame) {
    if (this.closed) return;
    const { case: codec, value } = frame.union;
    if (codec === 'vp9s' || codec === 'vp8s' || codec === 'av1s' || codec === 'h264s') {
      if (codec !== this.codec || !this.decoder) this.start(codec);
      for (const encoded of value.frames) this.decode(encoded);
    }
    if ((this.decoder?.decodeQueueSize ?? 0) > MAX_QUEUED) this.held += 1;
    else this.events.ready();
  }

  /** The next picture comes from another display, so the current ones are no use. */
  restart() {
    if (this.codec) this.start(this.codec);
  }

  close() {
    this.closed = true;
    this.stop();
  }

  private start(codec: Codec) {
    this.stop();
    this.codec = codec;
    this.waitingForKey = true;
    const decoder = new VideoDecoder({
      output: (picture) => {
        if (decoder === this.decoder) this.paint(picture);
        picture.close();
        this.release();
      },
      error: () => {
        if (decoder !== this.decoder) return;
        this.decoder = undefined;
        this.events.needKeyframe();
        this.release();
      },
    });
    decoder.configure(configFor(codec));
    this.decoder = decoder;
  }

  private stop() {
    const decoder = this.decoder;
    this.decoder = undefined;
    if (decoder && decoder.state !== 'closed') decoder.close();
    this.release();
  }

  private decode(encoded: EncodedVideoFrame) {
    if (!this.decoder) return;
    if (this.waitingForKey && !encoded.key) return;
    this.waitingForKey = false;
    this.sequence += 1;
    try {
      this.decoder.decode(
        new EncodedVideoChunk({
          type: encoded.key ? 'key' : 'delta',
          // Only the order matters: a live picture is shown as soon as it exists.
          timestamp: this.sequence,
          data: encoded.data as BufferSource,
        }),
      );
    } catch {
      this.decoder = undefined;
      this.events.needKeyframe();
    }
  }

  private release() {
    while (this.held > 0) {
      this.held -= 1;
      if (!this.closed) this.events.ready();
    }
  }

  private paint(picture: VideoFrame) {
    const { displayWidth: width, displayHeight: height } = picture;
    if (this.canvas.width !== width || this.canvas.height !== height) {
      this.canvas.width = width;
      this.canvas.height = height;
    }
    this.canvas.getContext('2d', { alpha: false })?.drawImage(picture, 0, 0);
  }
}
