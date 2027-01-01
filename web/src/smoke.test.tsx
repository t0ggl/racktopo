import type { ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import type { Session } from './api';
import { ErrorBoundary } from './App';
import { Shell } from './Shell';
import { SideTabs } from './SideTabs';
import { progressOf } from './setup';
import { UIProvider } from './uiSettings';

describe('frontend render smoke tests', () => {
  const renderShell = (session: Session, page: 'map' | 'racks') =>
    renderToStaticMarkup(
      <UIProvider initial={{ default_page: 'map', nav: ['map', 'racks'] }} onLoggedOut={() => undefined}>
        <Shell
          route={page === 'racks' ? { page: 'racks' } : { page: 'map' }}
          page={page}
          session={session}
          onLoggedOut={() => undefined}
        >
          <div data-testid="page-body">{page}</div>
        </Shell>
      </UIProvider>,
    );

  it('renders Shell in non-demo mode without crashing', () => {
    const html = renderShell({ mode: 'none', authenticated: true, demo: false }, 'map');
    expect(html).toContain('Map');
    expect(html).toContain('Racks');
    expect(html).toContain('data-testid="page-body"');
    expect(html).not.toContain('badge-demo');
  });

  it('renders Shell in demo mode with demo badge', () => {
    const html = renderShell({ mode: 'none', authenticated: true, demo: true }, 'racks');
    expect(html).toContain('Map');
    expect(html).toContain('Racks');
    expect(html).toContain('badge-demo');
  });

  it('renders SideTabs safely when setup progress is present and start page does not exist', () => {
    const html = renderToStaticMarkup(
      <UIProvider initial={{ default_page: 'map', nav: ['map', 'racks', 'nonexistent'] }} onLoggedOut={() => undefined}>
        <SideTabs current="map" slim={false} arranging={false} setup={{ done: 0, total: 4 }} />
      </UIProvider>,
    );
    expect(html).toContain('Map');
    expect(html).toContain('Racks');
    expect(html).not.toContain('nonexistent');
  });

  it('computes setup progress safely for empty API responses', () => {
    expect(
      progressOf({
        sources: [],
        kinds: [],
        alerts: { open: 0, incidents: [], targets: [], tests: [], rules: [], group_wait_s: 0, recovery_wait_s: 0 },
        mediaApps: 0,
        demo: false,
      }),
    ).toEqual({ network: false, servers: false, scanned: false, alerts: false, done: 0, total: 4 });
  });

  it('renders ErrorBoundary fallback UI instead of blank screen when a child throws', () => {
    const err = new Error('boom');
    const derived = ErrorBoundary.getDerivedStateFromError(err);
    const boundary = new ErrorBoundary({ children: <div>ok</div> });
    boundary.state = derived;
    const html = renderToStaticMarkup(boundary.render() as ReactElement);
    expect(html).toContain('RackTopo hit an unexpected error');
    expect(html).toContain('boom');
    expect(html).toContain('Reload');
  });
});
