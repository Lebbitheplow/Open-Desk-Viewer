import { describe, expect, it } from 'vitest';

import { androidButton, buttonMessage, moveMessage, toDevice, toPage, wheelMessage } from './input';

const none = { ctrlKey: false, altKey: false, shiftKey: false, metaKey: false };
const at = { x: 10, y: 20 };

describe('pointing', () => {
  const display = { left: 1920, top: 0, width: 1920, height: 1080 };
  const picture = { width: 1920, height: 1080 };

  it('maps a click through the bars beside the picture', () => {
    // Twice as wide as the picture's shape needs, so 240px bars left and right.
    const box = { left: 0, top: 0, width: 1440, height: 540 };
    expect(toDevice({ clientX: 240, clientY: 0 }, box, picture, display)).toEqual({ x: 1920, y: 0 });
    expect(toDevice({ clientX: 720, clientY: 270 }, box, picture, display)).toEqual({ x: 2880, y: 540 });
    expect(toDevice({ clientX: 5, clientY: 9999 }, box, picture, display)).toEqual({ x: 1920, y: 1079 });
  });

  it('uses the size of the display, not of a picture scaled down from it', () => {
    const box = { left: 0, top: 0, width: 960, height: 540 };
    const half = { width: 960, height: 540 };
    expect(toDevice({ clientX: 480, clientY: 270 }, box, half, display)).toEqual({ x: 2880, y: 540 });
    expect(toPage({ x: 2880, y: 540 }, box, half, display)).toEqual({ left: 480, top: 270 });
  });
});

describe('mouse messages', () => {
  // The values an Android device compares against, in InputService.kt.
  it('matches what a device expects', () => {
    expect(moveMessage(at, none, false).mask).toBe(0);
    expect(moveMessage(at, none, true).mask).toBe(8);
    expect(buttonMessage(at, { ...none, button: 0 }, true)?.mask).toBe(9);
    expect(buttonMessage(at, { ...none, button: 0 }, false)?.mask).toBe(10);
    expect(buttonMessage(at, { ...none, button: 2 }, false)?.mask).toBe(18);
    expect(androidButton('back', false).mask).toBe(66);
    expect(androidButton('home', true).mask).toBe(33);
    expect(androidButton('home', false).mask).toBe(34);
  });

  it('scrolls one step the right way', () => {
    expect(wheelMessage({ deltaX: 0, deltaY: 120 }, none, false)).toMatchObject({ mask: 3, x: 0, y: -1 });
    expect(wheelMessage({ deltaX: 0, deltaY: -120 }, none, true)?.mask).toBe(963);
    expect(wheelMessage({ deltaX: 0, deltaY: 120 }, none, true)?.mask).toBe(523331);
  });
});
