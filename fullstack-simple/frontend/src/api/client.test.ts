import { describe, expect, it } from 'vitest';
import { asList } from './client';

// A Go nil slice encodes as JSON `null`, not `[]`. asList is the transport-
// boundary guard that keeps `list.map(...)` from crashing into a blank page.
describe('asList', () => {
  it('turns null into an empty array', () => expect(asList(null)).toEqual([]));
  it('turns undefined (missing field) into an empty array', () => expect(asList(undefined)).toEqual([]));
  it('passes a real list through', () => expect(asList([1, 2])).toEqual([1, 2]));
});
