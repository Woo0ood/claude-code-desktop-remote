import { QueryClientProvider } from '@tanstack/react-query';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { TipProvider } from './ui/tip';
import { App, makeClient } from './app';
import { applyPrefs, language, prefs } from './domain/prefs';
import { registerWorker } from './features/notify/push';
import './domain/install';
import './styles.css';

// Notifications need a secure context; without one the app works the same, minus those.
if (window.isSecureContext && navigator.serviceWorker) {
  void registerWorker().catch(() => {});
  const tell = () => { void caches.open('ccdr-lang').then(c => c.put('/lang', new Response(language()))).catch(() => {}); };   // the worker cannot read localStorage
  tell(); prefs.subscribe(tell);
}
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', applyPrefs);
createRoot(document.getElementById('root')!).render(<StrictMode><QueryClientProvider client={makeClient()}><TipProvider><App /></TipProvider></QueryClientProvider></StrictMode>);
