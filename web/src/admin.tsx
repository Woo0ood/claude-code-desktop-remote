import { useEffect } from 'react';
import { createRoot } from 'react-dom/client';
import { TipProvider } from './ui/tip';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { applyPrefs, language } from './domain/prefs';
import { useT } from './i18n';
import { Toaster } from './ui/toast';
import icon from '../public/icon.svg?inline';
import { DevicesPage } from './admin/devices';
import { LogsPage } from './admin/logs';
import { OverviewPage } from './admin/overview';
import { SettingsPage } from './admin/settings';
import { Shell, useRoute } from './admin/shell';
import './styles.css';
import './admin.css';

function Control() {
  const t = useT();
  const locale = language();
  const page = useRoute();
  useEffect(() => { document.title = t('admin.title'); }, [t, locale]);
  return <>
    <Shell page={page}>
      {page === 'overview' && <OverviewPage />}
      {page === 'devices' && <DevicesPage />}
      {page === 'settings' && <SettingsPage />}
      {page === 'logs' && <LogsPage />}
    </Shell>
    <Toaster />
  </>;
}

applyPrefs();
// The tab icon, as a data: URL because the admin CSP allows no image files.
document.head.append(Object.assign(document.createElement('link'), { rel: 'icon', type: 'image/svg+xml', href: icon }));
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', applyPrefs);
createRoot(document.getElementById('root')!).render(
  <QueryClientProvider client={new QueryClient()}>
    <TipProvider><Control /></TipProvider>
  </QueryClientProvider>,
);
