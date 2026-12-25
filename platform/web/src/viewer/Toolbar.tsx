import type { ReactNode, RefObject } from 'react';

import type { ConnectionState, ViewerConnection } from './connection';
import { androidButton, lockScreen, pressKey, secureAttention, type AndroidAction } from './input';
import { ControlKey, ImageQuality } from './message_pb';

/** The device reads a longer press of the same button as Recents. */
const RECENTS_HOLD = 500;

interface ToolbarProps {
  title: string;
  customer?: string;
  state: ConnectionState;
  connection?: ViewerConnection;
  viewOnly: boolean;
  actualSize: boolean;
  onActualSize: (actual: boolean) => void;
  onTakeControl: () => void;
  onFullscreen: () => void;
  keyboard: RefObject<HTMLTextAreaElement>;
}

export function Toolbar(props: ToolbarProps) {
  const { title, customer, state, connection, viewOnly, actualSize, keyboard } = props;
  const live = state.phase === 'live';
  const android = state.platform === 'Android';
  const control = live && !viewOnly && state.canControl;

  function androidPress(action: AndroidAction) {
    connection?.sendMouse(androidButton(action, true));
    window.setTimeout(
      () => connection?.sendMouse(androidButton(action, false)),
      action === 'recents' ? RECENTS_HOLD : 50,
    );
  }

  return (
    <header className="flex shrink-0 items-center gap-2 overflow-x-auto border-b border-gray-700 bg-gray-900 px-3 py-1.5 text-sm text-gray-200">
      <div className="mr-2 min-w-0 whitespace-nowrap">
        <h1 className="inline font-medium text-white">{title}</h1>
        {customer && <span className="ml-2 text-gray-400">{customer}</span>}
      </div>
      {live && (
        <span
          className={`whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-medium ${
            control ? 'bg-green-900 text-green-200' : 'bg-gray-700 text-gray-200'
          }`}
        >
          {control ? 'Controlling' : 'Viewing'}
        </span>
      )}
      {live && Boolean(state.delay) && (
        <span className="whitespace-nowrap text-xs text-gray-400">{state.delay} ms</span>
      )}

      <div className="ml-auto flex items-center gap-1.5">
        {live && viewOnly && <Button onClick={props.onTakeControl}>Take control</Button>}

        {control && android && (
          <>
            <Button onClick={() => androidPress('back')}>Back</Button>
            <Button onClick={() => androidPress('home')}>Home</Button>
            <Button onClick={() => androidPress('recents')}>Recents</Button>
          </>
        )}
        {control && !android && (
          <>
            <Button onClick={() => connection?.sendKey(secureAttention(state.platform))}>
              Ctrl+Alt+Del
            </Button>
            <Button onClick={() => connection?.sendKey(pressKey(ControlKey.Meta))}>
              {state.platform === 'Windows' ? 'Start' : 'Super'}
            </Button>
            <Button onClick={() => connection?.sendKey(lockScreen())}>Lock</Button>
          </>
        )}
        {control && window.matchMedia('(pointer: coarse)').matches && (
          <Button onClick={() => keyboard.current?.focus()}>Keyboard</Button>
        )}

        {live && state.displays.length > 1 && (
          <select
            aria-label="Display"
            value={state.display}
            onChange={(event) => connection?.switchDisplay(Number(event.target.value))}
            className="rounded border border-gray-600 bg-gray-800 px-2 py-1 text-xs"
          >
            {state.displays.map((display, index) => (
              <option key={index} value={index}>
                Display {index + 1} ({display.width} x {display.height})
              </option>
            ))}
          </select>
        )}
        {live && (
          <>
            <select
              aria-label="Picture quality"
              defaultValue={ImageQuality.Balanced}
              onChange={(event) => connection?.setQuality(Number(event.target.value))}
              className="rounded border border-gray-600 bg-gray-800 px-2 py-1 text-xs"
            >
              <option value={ImageQuality.Best}>Best quality</option>
              <option value={ImageQuality.Balanced}>Balanced</option>
              <option value={ImageQuality.Low}>Fastest</option>
            </select>
            <Button onClick={() => props.onActualSize(!actualSize)}>
              {actualSize ? 'Fit to window' : 'Actual size'}
            </Button>
            <Button onClick={props.onFullscreen}>Full screen</Button>
          </>
        )}
        {state.phase !== 'ended' && (
          <button
            type="button"
            onClick={() => connection?.close()}
            className="whitespace-nowrap rounded bg-red-600 px-2.5 py-1 text-xs font-medium text-white hover:bg-red-500"
          >
            End
          </button>
        )}
      </div>
    </header>
  );
}

function Button({ children, onClick }: { children: ReactNode; onClick: () => void }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="whitespace-nowrap rounded border border-gray-600 bg-gray-800 px-2.5 py-1 text-xs font-medium hover:bg-gray-700"
    >
      {children}
    </button>
  );
}
