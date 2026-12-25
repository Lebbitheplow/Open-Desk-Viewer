/** Shows the device's own pointer: as this pointer, or drawn over the picture. */
import { decompress } from 'fzstd';

import type { CursorData } from './message_pb';

/** Browsers ignore a cursor image larger than this. */
const MAX_SIZE = 128;
const MAX_CACHED = 64;

interface Shape {
  url: string;
  hotx: number;
  hoty: number;
}

export class RemoteCursor {
  private readonly shapes = new Map<bigint, Shape>();

  constructor(
    private readonly surface: HTMLElement,
    private readonly overlay: HTMLImageElement | null,
  ) {}

  show({ id, data }: { id: bigint; data?: CursorData }) {
    if (data) {
      const shape = render(data);
      if (shape) {
        if (this.shapes.size >= MAX_CACHED) this.shapes.clear();
        this.shapes.set(id, shape);
      }
    }
    const shape = this.shapes.get(id);
    this.surface.style.cursor = shape
      ? `url("${shape.url}") ${shape.hotx} ${shape.hoty}, default`
      : 'default';
    if (this.overlay && shape) {
      this.overlay.src = shape.url;
      this.overlay.style.transform = `translate(${-shape.hotx}px, ${-shape.hoty}px)`;
    }
  }

  moveTo(left: number, top: number) {
    if (!this.overlay) return;
    this.overlay.style.left = `${left}px`;
    this.overlay.style.top = `${top}px`;
    this.overlay.hidden = !this.overlay.src;
  }
}

function render({ width, height, hotx, hoty, colors }: CursorData): Shape | undefined {
  if (width < 1 || height < 1 || width > MAX_SIZE || height > MAX_SIZE) return undefined;
  const expected = width * height * 4;
  const pixels = colors.length === expected ? colors : decompress(colors);
  if (pixels.length !== expected) return undefined;

  const canvas = document.createElement('canvas');
  canvas.width = width;
  canvas.height = height;
  const context = canvas.getContext('2d');
  if (!context) return undefined;
  context.putImageData(new ImageData(new Uint8ClampedArray(pixels), width, height), 0, 0);
  return {
    url: canvas.toDataURL('image/png'),
    hotx: Math.min(Math.max(hotx, 0), width - 1),
    hoty: Math.min(Math.max(hoty, 0), height - 1),
  };
}
