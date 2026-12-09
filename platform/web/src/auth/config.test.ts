import { describe, expect, it } from 'vitest';
import { safeReturnPath } from './config';

describe('safeReturnPath', () => {
  it('returns to the page the sign-in started on', () => {
    expect(safeReturnPath('/claim/ABCD-EFGH')).toBe('/claim/ABCD-EFGH');
    expect(safeReturnPath('/devices?q=acme')).toBe('/devices?q=acme');
  });

  it('refuses anything that would leave the portal', () => {
    for (const unsafe of ['https://evil.example', '//evil.example/x', '/\\evil.example', 'claim/x']) {
      expect(safeReturnPath(unsafe)).toBe('/');
    }
  });

  it('falls back to the dashboard when there is nothing usable', () => {
    expect(safeReturnPath(undefined)).toBe('/');
    expect(safeReturnPath(42)).toBe('/');
    expect(safeReturnPath('/callback')).toBe('/');
    expect(safeReturnPath('/callback?code=x&state=y')).toBe('/');
  });
});
