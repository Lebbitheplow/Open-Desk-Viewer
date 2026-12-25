import { createRef } from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

import type { ConnectionState, ViewerConnection } from './connection';
import { Screen } from './Screen';

/** Pastes into a device and returns what was sent to it. */
function paste(platform: string, canCopy: boolean) {
  const sendKey = vi.fn();
  const sendClipboard = vi.fn();
  const state: ConnectionState = {
    phase: 'live',
    platform,
    displays: [],
    display: 0,
    canControl: true,
    canCopy,
  };
  render(
    <Screen
      connection={{ sendKey, sendClipboard } as unknown as ViewerConnection}
      state={state}
      viewOnly={false}
      actualSize={false}
      canvas={createRef()}
      surface={createRef()}
      overlay={createRef()}
      keyboard={createRef()}
    />
  );
  fireEvent.paste(screen.getByLabelText('Keyboard input for the remote screen'), {
    clipboardData: { getData: () => 'hello' },
  });
  return { sendKey, sendClipboard };
}

describe('pasting', () => {
  it('types the text on Android', () => {
    const { sendKey, sendClipboard } = paste('Android', true);
    expect(sendKey).toHaveBeenCalledTimes(1);
    expect(sendClipboard).not.toHaveBeenCalled();
  });

  it('sends nothing to an Android device that does not share its clipboard', () => {
    expect(paste('Android', false).sendKey).not.toHaveBeenCalled();
  });

  it('goes through the clipboard everywhere else', () => {
    expect(paste('Linux', true).sendClipboard).toHaveBeenCalledWith('hello');
  });
});
