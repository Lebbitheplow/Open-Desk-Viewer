import { useCallback, useEffect, useRef, useState, type RefObject } from 'react';
import { useQueryClient } from '@tanstack/react-query';

import { apiClient, ApiError, type ViewerTicket } from '../lib/api';
import { ViewerConnection, type ConnectionState } from './connection';
import { RemoteCursor } from './cursor';
import { toPage } from './input';
import { describeEnd } from './reasons';
import { probeDecoding, VideoPlayer } from './video';

/** How often a connection that dropped is reopened before asking. */
const MAX_RETRIES = 3;

const initial: ConnectionState = {
  phase: 'connecting',
  platform: '',
  displays: [],
  display: 0,
  canControl: true,
  canCopy: true,
};

export interface Viewer {
  state: ConnectionState;
  session?: ViewerTicket;
  connection?: ViewerConnection;
  /** Whether the screen was ever shown, so there is something to write a note about. */
  wasLive: boolean;
  reconnecting: boolean;
  connect: () => void;
}

interface Surfaces {
  canvas: RefObject<HTMLCanvasElement | null>;
  surface: RefObject<HTMLElement | null>;
  overlay: RefObject<HTMLImageElement | null>;
}

/** useViewer opens a session on the device and keeps it going. */
export function useViewer(deviceId: string, viewOnly: boolean, surfaces: Surfaces): Viewer {
  const queryClient = useQueryClient();
  const [attempt, setAttempt] = useState(0);
  const [state, setState] = useState<ConnectionState>(initial);
  const [session, setSession] = useState<ViewerTicket>();
  const [connection, setConnection] = useState<ViewerConnection>();
  const [wasLive, setWasLive] = useState(false);
  const [reconnecting, setReconnecting] = useState(false);
  const retries = useRef(0);
  const surfacesRef = useRef(surfaces);
  surfacesRef.current = surfaces;

  const connect = useCallback(() => {
    retries.current = 0;
    setWasLive(false);
    setAttempt((n) => n + 1);
  }, []);

  useEffect(() => {
    let cancelled = false;
    let live = false;
    let current: ViewerConnection | undefined;
    let player: VideoPlayer | undefined;
    let timer: number | undefined;

    const fail = (code: string, message?: string) =>
      setState({ ...initial, phase: 'ended', ended: describeEnd(code, message) });

    const follow = (next: ConnectionState) => {
      if (cancelled) return;
      if (next.phase === 'live' && !live) {
        live = true;
        retries.current = 0;
        setWasLive(true);
        setReconnecting(false);
      }
      if (next.phase === 'ended') {
        player?.close();
        // Only a dropped connection is worth retrying. Every other ending was
        // somebody's decision, or will happen again.
        if (next.ended?.code === 'connection_lost' && (live || retries.current > 0) && retries.current < MAX_RETRIES) {
          setReconnecting(true);
          timer = window.setTimeout(() => setAttempt((n) => n + 1), 1000 * 2 ** retries.current);
          retries.current += 1;
          setState({ ...next, phase: 'connecting' });
          return;
        }
        setReconnecting(false);
      }
      setState(next);
    };

    async function open() {
      const { canvas, surface, overlay } = surfacesRef.current;
      const decoding = await probeDecoding();
      if (cancelled || !canvas.current || !surface.current) return;
      if (!decoding) return fail('unsupported_browser');

      let ticket: ViewerTicket;
      let me;
      try {
        me = await queryClient.ensureQueryData({ queryKey: ['me'], queryFn: () => apiClient.getMe() });
        if (cancelled) return;
        ticket = await apiClient.createViewerSession(deviceId, viewOnly);
      } catch (error) {
        if (cancelled) return;
        const status = error instanceof ApiError ? error.status : 0;
        const code = { 401: 'signed_out', 403: 'not_allowed' }[status] ?? 'not_opened';
        fail(code, error instanceof Error ? error.message : undefined);
        return;
      }
      if (cancelled) return;
      setSession(ticket);

      const cursor = new RemoteCursor(surface.current, overlay.current);
      const opened = new ViewerConnection({
        url: apiClient.viewerStreamUrl(ticket),
        ticket: ticket.ticket,
        rustdeskId: ticket.rustdesk_id,
        viewOnly: ticket.view_only,
        technician: { id: `portal-${me.id}`, name: me.display_name || me.email },
        decoding,
        loginProof: async (salt, challenge) => {
          try {
            return await apiClient.getLoginProof(ticket.id, salt, challenge);
          } catch (error) {
            if (error instanceof ApiError && error.status === 404) return undefined;
            throw error;
          }
        },
        onState: follow,
        onVideo: (frame) => player?.push(frame),
        onDisplay: () => player?.restart(),
        onCursor: (shape) => cursor.show(shape),
        onCursorPosition: (x, y, display) => {
          const { canvas, surface } = surfacesRef.current;
          if (!canvas.current || !surface.current) return;
          const at = toPage({ x, y }, canvas.current.getBoundingClientRect(), canvas.current, display);
          const origin = surface.current.getBoundingClientRect();
          cursor.moveTo(
            at.left - origin.left + surface.current.scrollLeft,
            at.top - origin.top + surface.current.scrollTop,
          );
        },
        onClipboard: (text) => {
          // Refused when the tab is not focused, which is the right answer: a
          // background tab should not change what is on the clipboard.
          void navigator.clipboard?.writeText(text).catch(() => undefined);
        },
      });
      current = opened;
      player = new VideoPlayer(canvas.current, {
        ready: () => opened.videoReceived(),
        needKeyframe: () => opened.refreshVideo(),
      });
      setConnection(opened);
    }

    setState(initial);
    // Deferred so that an effect React runs twice opens one session, not two.
    const start = window.setTimeout(() => void open());

    return () => {
      cancelled = true;
      window.clearTimeout(start);
      window.clearTimeout(timer);
      current?.close();
      player?.close();
      setConnection(undefined);
    };
  }, [deviceId, viewOnly, attempt, queryClient]);

  return { state, session, connection, wasLive, reconnecting, connect };
}
