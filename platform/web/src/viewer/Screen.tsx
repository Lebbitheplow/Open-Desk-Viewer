import {
  useEffect,
  useRef,
  type CompositionEvent,
  type FormEvent,
  type KeyboardEvent,
  type PointerEvent,
  type ClipboardEvent,
  type RefObject,
} from 'react';

import type { ConnectionState, ViewerConnection } from './connection';
import {
  buttonMessage,
  keyMessage,
  moveMessage,
  pressKey,
  toDevice,
  typeText,
  wheelMessage,
  type KeyMessage,
} from './input';
import { ControlKey } from './message_pb';

/** The device applies a clipboard on another thread, so paste waits for it. */
const PASTE_DELAY = 200;

const onMac = /mac/i.test(navigator.userAgent);

interface ScreenProps {
  connection?: ViewerConnection;
  state: ConnectionState;
  viewOnly: boolean;
  actualSize: boolean;
  canvas: RefObject<HTMLCanvasElement>;
  surface: RefObject<HTMLDivElement>;
  overlay: RefObject<HTMLImageElement>;
  keyboard: RefObject<HTMLTextAreaElement>;
}

/** Screen is the picture, and everything typed or pointed at it. */
export function Screen(props: ScreenProps) {
  const { connection, state, viewOnly, actualSize, canvas, surface, overlay, keyboard } = props;
  const live = state.phase === 'live';
  const android = state.platform === 'Android';
  const display = state.displays[state.display];

  const pendingMove = useRef<{ event: globalThis.PointerEvent; frame: number }>();
  /** The button that is down. A second one pressed meanwhile is not reported. */
  const held = useRef<number>();
  const loneMeta = useRef(false);

  useEffect(() => {
    if (live && !viewOnly && window.matchMedia('(pointer: fine)').matches) keyboard.current?.focus();
  }, [live, viewOnly, keyboard]);

  function locate(event: { clientX: number; clientY: number }) {
    const element = canvas.current;
    if (!element || !display) return undefined;
    return toDevice(event, element.getBoundingClientRect(), element, display);
  }

  function flushMove() {
    const pending = pendingMove.current;
    if (!pending) return;
    cancelAnimationFrame(pending.frame);
    pendingMove.current = undefined;
    const at = locate(pending.event);
    if (at) connection?.sendMouse(moveMessage(at, pending.event, held.current === 0));
  }

  // One move per painted frame. A mouse can report a thousand a second.
  function queueMove(event: globalThis.PointerEvent) {
    if (pendingMove.current) {
      pendingMove.current.event = event;
      return;
    }
    pendingMove.current = { event, frame: requestAnimationFrame(flushMove) };
  }

  function onButton(event: PointerEvent, down: boolean) {
    if (viewOnly || !live) return;
    event.preventDefault();
    // Release what was pressed: with two buttons down, the browser names the
    // last one let go, and the first would stay held on the device.
    const button = down ? event.button : held.current;
    if (button === undefined) return;
    if (down) {
      event.currentTarget.setPointerCapture(event.pointerId);
      // A tap must not raise the on-screen keyboard; the toolbar has a button.
      if (event.pointerType !== 'touch') keyboard.current?.focus();
      loneMeta.current = false;
    }
    // The press happens where the device thinks the pointer is.
    queueMove(event.nativeEvent);
    flushMove();
    const at = locate(event);
    const { ctrlKey, altKey, shiftKey, metaKey } = event;
    const message = at && buttonMessage(at, { button, ctrlKey, altKey, shiftKey, metaKey }, down);
    if (message) connection?.sendMouse(message);
    held.current = down ? button : undefined;
  }

  const scrolled = useRef(0);
  const onWheel = (event: WheelEvent) => {
    if (viewOnly || !live) return;
    event.preventDefault();
    const unit = event.deltaMode === WheelEvent.DOM_DELTA_PIXEL ? 1 : 33;
    const delta = (event.deltaY || event.deltaX) * unit;
    // A wheel sends one large step per notch, a trackpad many small ones.
    if (Math.abs(delta) < 50) {
      scrolled.current += delta;
      if (Math.abs(scrolled.current) < 50) return;
    }
    scrolled.current = 0;
    flushMove();
    const message = wheelMessage(event, event, android);
    if (message) connection?.sendMouse(message);
  };

  const send = (message: KeyMessage) => connection?.sendKey(message);

  function onKeyDown(event: KeyboardEvent) {
    if (event.nativeEvent.isComposing) return;
    // On a Mac the shortcuts a technician reaches for are on Command, and on
    // every other device the same shortcuts are on Ctrl.
    const swap = onMac && event.metaKey && state.platform !== 'Mac OS';
    const input = {
      key: event.key,
      ctrlKey: event.ctrlKey || swap,
      altKey: event.altKey,
      shiftKey: event.shiftKey,
      metaKey: event.metaKey && !swap,
      altGraph: event.getModifierState('AltGraph'),
    };
    loneMeta.current = event.key === 'Meta' && !onMac;

    // Left to the browser, which answers with a paste event carrying the text.
    // Reading the clipboard any other way needs a permission prompt.
    if (input.key.toLowerCase() === 'v' && (input.ctrlKey || input.metaKey) && !input.altKey) return;

    const message = keyMessage(input);
    if (!message) return;
    event.preventDefault();
    send(message);
  }

  function onKeyUp(event: KeyboardEvent) {
    if (event.key === 'Meta' && loneMeta.current) send(pressKey(ControlKey.Meta));
    loneMeta.current = false;
  }

  function onPaste(event: ClipboardEvent) {
    event.preventDefault();
    const text = event.clipboardData.getData('text/plain');
    // Android is sent pasted text as typing, which the device cannot tell from
    // a keyboard, so the rule against sharing the clipboard is kept here.
    if (android) {
      if (!state.canCopy) return;
      if (text) send(typeText(text));
      return;
    }
    const modifier = state.platform === 'Mac OS' ? { metaKey: true } : { ctrlKey: true };
    const paste = keyMessage({
      key: 'v', ctrlKey: false, altKey: false, shiftKey: false, metaKey: false, ...modifier,
    });
    if (text) connection?.sendClipboard(text);
    window.setTimeout(() => paste && send(paste), text ? PASTE_DELAY : 0);
  }

  // Composed characters, and on-screen keyboards that send no usable keys,
  // arrive as text in the hidden field.
  function flushText(event: FormEvent<HTMLTextAreaElement> | CompositionEvent<HTMLTextAreaElement>) {
    if ('isComposing' in event.nativeEvent && event.nativeEvent.isComposing) return;
    const field = event.currentTarget;
    if (field.value) send(typeText(field.value));
    field.value = '';
  }

  const onBeforeInput = (event: InputEvent) => {
    if (event.inputType === 'deleteContentBackward') send(pressKey(ControlKey.Backspace));
    else if (event.inputType === 'insertLineBreak') send(pressKey(ControlKey.Return));
    else return;
    event.preventDefault();
  };

  // React attaches wheel listeners as passive, which cannot stop the page
  // scrolling or zooming underneath, and its beforeinput is not the browser's.
  const native = useRef({ onWheel, onBeforeInput });
  native.current = { onWheel, onBeforeInput };
  useEffect(() => {
    const screen = surface.current;
    const field = keyboard.current;
    const wheel = (event: WheelEvent) => native.current.onWheel(event);
    const beforeInput = (event: InputEvent) => native.current.onBeforeInput(event);
    screen?.addEventListener('wheel', wheel, { passive: false });
    field?.addEventListener('beforeinput', beforeInput);
    return () => {
      screen?.removeEventListener('wheel', wheel);
      field?.removeEventListener('beforeinput', beforeInput);
    };
  }, [surface, keyboard]);

  return (
    <div
      ref={surface}
      data-testid="remote-screen"
      onPointerMove={(event) => {
        if (!viewOnly && live) queueMove(event.nativeEvent);
      }}
      onPointerDown={(event) => onButton(event, true)}
      onPointerUp={(event) => onButton(event, false)}
      onPointerCancel={(event) => onButton(event, false)}
      onContextMenu={(event) => event.preventDefault()}
      className={`relative min-h-0 flex-1 touch-none select-none bg-black ${
        actualSize ? 'overflow-auto' : 'overflow-hidden'
      } ${live ? '' : 'invisible'}`}
    >
      <canvas
        ref={canvas}
        className={actualSize ? 'block max-w-none' : 'block h-full w-full object-contain'}
      />
      {viewOnly && (
        <img ref={overlay} alt="" hidden className="pointer-events-none absolute max-w-none" />
      )}
      <textarea
        ref={keyboard}
        aria-label="Keyboard input for the remote screen"
        autoCapitalize="off"
        autoComplete="off"
        autoCorrect="off"
        spellCheck={false}
        disabled={!live || viewOnly}
        onKeyDown={onKeyDown}
        onKeyUp={onKeyUp}
        onPaste={onPaste}
        onInput={flushText}
        onCompositionEnd={flushText}
        className="pointer-events-none fixed left-0 top-0 h-px w-px opacity-0"
      />
    </div>
  );
}
