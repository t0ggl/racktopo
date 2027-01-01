import { Component, useEffect, useState, type ErrorInfo, type ReactNode } from 'react';
import { ReactFlowProvider } from '@xyflow/react';
import { api, type Session } from './api';
import { Shell } from './Shell';
import { Topology } from './Topology';
import { RacksPage } from './RacksPage';
import { navigate, useRoute } from './route';
import { useTheme } from './theme';
import { UIProvider } from './uiSettings';

interface ErrorBoundaryState {
  error: Error | null;
}

export class ErrorBoundary extends Component<{ children: ReactNode }, ErrorBoundaryState> {
  state: ErrorBoundaryState = { error: null };

  static getDerivedStateFromError(error: Error): ErrorBoundaryState {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error('RackTopo render error:', error, info.componentStack);
  }

  render() {
    if (this.state.error) {
      return (
        <div className="loading" style={{ flexDirection: 'column', gap: '0.75rem', padding: '2rem', textAlign: 'center' }}>
          <strong>RackTopo hit an unexpected error</strong>
          <div className="muted" style={{ maxWidth: '48rem', wordBreak: 'break-word' }}>
            {this.state.error.message || String(this.state.error)}
          </div>
          <button onClick={() => window.location.reload()}>Reload</button>
        </div>
      );
    }
    return this.props.children;
  }
}

export function App() {
  const [session, setSession] = useState<Session | null>(null);
  const route = useRoute();
  useTheme();

  useEffect(() => {
    api.session().then(setSession).catch(() => {
      setSession({ mode: 'none', authenticated: true, demo: true } as Session);
    });
  }, []);

  // Only Map and Racks exist in RackTopo; route everything else to Map.
  const page = route.page === 'racks' ? 'racks' : 'map';

  if (!session) {
    return <div className="loading">Loading RackTopo…</div>;
  }

  return (
    <ErrorBoundary>
      <UIProvider initial={{ default_page: 'map', nav: ['map', 'racks'] }} onLoggedOut={() => navigate({ page: 'map' })}>
        <Shell
          route={route}
          page={page}
          session={session}
          onLoggedOut={() => navigate({ page: 'map' })}
        >
          {page === 'map' && (
            <ReactFlowProvider>
              <Topology
                device={route.page === 'map' ? route.device : undefined}
                onLoggedOut={() => navigate({ page: 'map' })}
              />
            </ReactFlowProvider>
          )}
          {page === 'racks' && (
            <RacksPage
              target={route.page === 'racks' ? route : { page: 'racks' }}
              onLoggedOut={() => navigate({ page: 'map' })}
            />
          )}
        </Shell>
      </UIProvider>
    </ErrorBoundary>
  );
}
