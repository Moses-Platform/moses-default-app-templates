import { afterEach, describe, expect, it, vi } from 'vitest';
import { asList, getMe } from './client';

// /api/v1/me used to return `roles: null` for a user without roles; code that
// did `me.roles.includes(...)` then crashed and the app rendered a blank page
// right after sign-in. getMe must always hand the app an array.
function respondWith(body: unknown, status = 200) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })),
  );
}

describe('getMe', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('normalises roles: null to an empty array', async () => {
    respondWith({ authenticated: true, subject: 's', roles: null });
    expect((await getMe())?.roles).toEqual([]);
  });

  it('normalises a missing roles field to an empty array', async () => {
    respondWith({ authenticated: true, subject: 's' });
    expect((await getMe())?.roles).toEqual([]);
  });

  it('keeps real roles', async () => {
    respondWith({ authenticated: true, subject: 's', roles: ['admin'] });
    expect((await getMe())?.roles).toEqual(['admin']);
  });

  it('is null when anonymous (401)', async () => {
    respondWith({}, 401);
    expect(await getMe()).toBeNull();
  });
});

describe('asList', () => {
  it('turns null/undefined into an empty array and keeps real lists', () => {
    expect(asList(null)).toEqual([]);
    expect(asList(undefined)).toEqual([]);
    expect(asList([1, 2])).toEqual([1, 2]);
  });
});
