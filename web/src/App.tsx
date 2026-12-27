import { useEffect, useState } from 'react';
import { ReactFlowProvider } from '@xyflow/react';
import { api, type Session } from './api';
import { Shell } from './Shell';
import { Topology } from './Topology';
import { RacksPage } from './RacksPage';
import { navigate, useRoute } from './route';
import { useTheme } from './theme';
import { UIProvider } from './uiSettings';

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
  );
}
