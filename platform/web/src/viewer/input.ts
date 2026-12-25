/** Turns browser input into the device's input messages. */
import { create, type MessageInitShape } from '@bufbuild/protobuf';

import { ControlKey, KeyEventSchema, MouseEventSchema } from './message_pb';

export type KeyMessage = MessageInitShape<typeof KeyEventSchema>;
export type MouseMessage = MessageInitShape<typeof MouseEventSchema>;

const MOVE = 0;
const DOWN = 1;
const UP = 2;
const WHEEL = 3;

const LEFT = 1;
const RIGHT = 2;
const MIDDLE = 4;
const BACK = 8;
const FORWARD = 16;
/** In the order of PointerEvent.button. */
const buttons = [LEFT, MIDDLE, RIGHT, BACK, FORWARD];

/** An Android device takes one wheel step as a button of its own. */
const ANDROID_WHEEL_UP = 963;
const ANDROID_WHEEL_DOWN = 523331;

export interface Point {
  x: number;
  y: number;
}

interface Modifiers {
  ctrlKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
  metaKey: boolean;
}

function modifiersOf(event: Modifiers): ControlKey[] {
  const held: ControlKey[] = [];
  if (event.ctrlKey) held.push(ControlKey.Control);
  if (event.altKey) held.push(ControlKey.Alt);
  if (event.shiftKey) held.push(ControlKey.Shift);
  if (event.metaKey) held.push(ControlKey.Meta);
  return held;
}

export function moveMessage(at: Point, event: Modifiers, dragging: boolean): MouseMessage {
  const mask = MOVE | (dragging ? LEFT << 3 : 0);
  return create(MouseEventSchema, { mask, ...at, modifiers: modifiersOf(event) });
}

export function buttonMessage(
  at: Point,
  event: Modifiers & { button: number },
  down: boolean,
): MouseMessage | undefined {
  const button = buttons[event.button];
  if (!button) return undefined;
  const mask = (down ? DOWN : UP) | (button << 3);
  return create(MouseEventSchema, { mask, ...at, modifiers: modifiersOf(event) });
}

/** One step per notch: the device applies its own scroll speed. */
export function wheelMessage(
  delta: { deltaX: number; deltaY: number },
  event: Modifiers,
  android: boolean,
): MouseMessage | undefined {
  const x = 0 - Math.sign(delta.deltaX);
  const y = 0 - Math.sign(delta.deltaY);
  if (android) {
    if (y === 0) return undefined;
    return create(MouseEventSchema, { mask: y > 0 ? ANDROID_WHEEL_UP : ANDROID_WHEEL_DOWN });
  }
  if (x === 0 && y === 0) return undefined;
  return create(MouseEventSchema, { mask: WHEEL, x, y, modifiers: modifiersOf(event) });
}

export type AndroidAction = 'back' | 'home' | 'recents';

/** Android's navigation, which the device reads from the extra mouse buttons. */
export function androidButton(action: AndroidAction, down: boolean): MouseMessage {
  const button = action === 'back' ? BACK : MIDDLE;
  return create(MouseEventSchema, { mask: (down ? DOWN : UP) | (button << 3) });
}

const named: Record<string, ControlKey> = {
  Enter: ControlKey.Return,
  Backspace: ControlKey.Backspace,
  Tab: ControlKey.Tab,
  Escape: ControlKey.Escape,
  Delete: ControlKey.Delete,
  Insert: ControlKey.Insert,
  Home: ControlKey.Home,
  End: ControlKey.End,
  PageUp: ControlKey.PageUp,
  PageDown: ControlKey.PageDown,
  ArrowUp: ControlKey.UpArrow,
  ArrowDown: ControlKey.DownArrow,
  ArrowLeft: ControlKey.LeftArrow,
  ArrowRight: ControlKey.RightArrow,
  F1: ControlKey.F1,
  F2: ControlKey.F2,
  F3: ControlKey.F3,
  F4: ControlKey.F4,
  F5: ControlKey.F5,
  F6: ControlKey.F6,
  F7: ControlKey.F7,
  F8: ControlKey.F8,
  F9: ControlKey.F9,
  F10: ControlKey.F10,
  F11: ControlKey.F11,
  F12: ControlKey.F12,
  ContextMenu: ControlKey.Apps,
  PrintScreen: ControlKey.Snapshot,
  Pause: ControlKey.Pause,
  ScrollLock: ControlKey.Scroll,
};

interface KeyInput extends Modifiers {
  key: string;
  code?: string;
  altGraph?: boolean;
}

/**
 * keyMessage turns one key press into one whole press on the device.
 *
 * Each message names the modifiers it was pressed with, and the device releases
 * them again itself. Sending separate down and up messages would leave a key
 * held on the device whenever the matching up was lost: to a tab switch, or to
 * a connection that dropped at the wrong moment.
 *
 * undefined means the browser should handle the key, because it is a modifier
 * on its own or the start of a composed character.
 */
export function keyMessage(event: KeyInput): KeyMessage | undefined {
  const modifiers = modifiersOf(event);
  const control = named[event.key];
  if (control !== undefined) return pressKey(control, modifiers);

  // "Dead", "Process" and the modifiers themselves are all longer than one.
  if ([...event.key].length !== 1) return undefined;

  // AltGr arrives as Ctrl and Alt together, and here it only selects a character.
  const shortcut =
    !event.altGraph && (event.ctrlKey || event.metaKey || (event.altKey && event.key < '\x7f'));
  if (!shortcut) return typeText(event.key);
  if (event.key === ' ') return pressKey(ControlKey.Space, modifiers);

  // A device types the character it is given, so the case has to agree with
  // Shift rather than with Caps Lock.
  const letter = event.shiftKey ? event.key.toUpperCase() : event.key.toLowerCase();
  const character = letter.codePointAt(0) ?? 0;
  return create(KeyEventSchema, { press: true, modifiers, union: { case: 'chr', value: character } });
}

/** typeText sends characters rather than keys, so keyboard layouts need not match. */
export function typeText(text: string): KeyMessage {
  return create(KeyEventSchema, { press: true, union: { case: 'seq', value: text } });
}

export function pressKey(key: ControlKey, modifiers: ControlKey[] = []): KeyMessage {
  return create(KeyEventSchema, { press: true, modifiers, union: { case: 'controlKey', value: key } });
}

/** secureAttention is Ctrl+Alt+Del, which only Windows treats as special. */
export function secureAttention(platform: string): KeyMessage {
  if (platform !== 'Windows') {
    return pressKey(ControlKey.Delete, [ControlKey.Control, ControlKey.Alt]);
  }
  return create(KeyEventSchema, {
    down: true,
    union: { case: 'controlKey', value: ControlKey.CtrlAltDel },
  });
}

export function lockScreen(): KeyMessage {
  return create(KeyEventSchema, {
    down: true,
    union: { case: 'controlKey', value: ControlKey.LockScreen },
  });
}

interface Box {
  left: number;
  top: number;
  width: number;
  height: number;
}

function fit(box: Box, picture: { width: number; height: number }) {
  const scale = Math.min(box.width / picture.width, box.height / picture.height) || 1;
  return {
    scale,
    left: box.left + (box.width - picture.width * scale) / 2,
    top: box.top + (box.height - picture.height * scale) / 2,
  };
}

/** toPage is the inverse of toDevice, for drawing the device's own pointer. */
export function toPage(
  at: Point,
  box: Box,
  picture: { width: number; height: number },
  display: Box,
): { left: number; top: number } {
  const { scale, left, top } = fit(box, picture);
  return {
    left: left + ((at.x - display.left) / display.width) * picture.width * scale,
    top: top + ((at.y - display.top) / display.height) * picture.height * scale,
  };
}

/**
 * toDevice maps a point on the page to a point on the device's display.
 *
 * box is the element and picture is what it shows: when they have different
 * shapes the picture is centred with bars beside it, and a click on a bar is
 * clamped to the nearest edge.
 */
export function toDevice(
  client: { clientX: number; clientY: number },
  box: Box,
  picture: { width: number; height: number },
  display: Box,
): Point {
  const { scale, left, top } = fit(box, picture);
  const fraction = (value: number, size: number) => Math.min(Math.max(value / (size * scale), 0), 1);
  const x = Math.floor(fraction(client.clientX - left, picture.width) * display.width);
  const y = Math.floor(fraction(client.clientY - top, picture.height) * display.height);
  return {
    x: display.left + Math.min(x, display.width - 1),
    y: display.top + Math.min(y, display.height - 1),
  };
}
