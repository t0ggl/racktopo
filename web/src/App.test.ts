import { describe, expect, it } from 'vitest';
import { speedColor, speedText } from './cables';
import { pages } from './pages';

describe('RackTopo (Map & Racks)', () => {
  it('exposes only Map and Racks in navigation', () => {
    expect(pages.map((p) => p.page)).toEqual(['map', 'racks']);
  });

  it('uses speed bands', () => {
    expect(speedText(10000)).toBe('10G');
    expect(speedColor(10000)).toBe('#f07f1d');
    expect(speedColor(2500)).toBe('#22b8c4');
    expect(speedColor(1000)).toBe('#2f7de1');
  });
});
