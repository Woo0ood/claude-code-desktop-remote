import { QueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { createBrowserRouter, Navigate, useRouteError } from 'react-router';
import { RouterProvider } from 'react-router/dom';
import { Banner } from './features/connection/banner';
import { Quick } from './features/overview/quick';
import { ApprovalCard } from './features/session/approval-card';
import { DialogCard } from './features/session/dialog-card';
import { OfferCard } from './features/session/offer-card';
import { QuestionCard } from './features/session/question-card';
import { Controls } from './features/controls/controls';
import { ControlsSheet, Tools } from './features/controls/open';
import { PaneSheet } from './features/panes';
import { NewTask } from './features/new-task/new-task';
import type { DeckProps } from './features/session/session-page';
import { SplitPage } from './features/split/split-view';
import { Settings } from './features/settings/settings';
import { ScheduledTasks } from './features/schedule/schedule';
import { applyPrefs } from './domain/prefs';
import { useT } from './i18n';
import { Shell } from './shell';
import { Button } from './ui/button';

export const makeClient = () => /* networkMode: the server is often this very computer, which needs no network */ new QueryClient({ defaultOptions: { queries: { networkMode: 'always', retry: 1, retryDelay: 800, staleTime: 2000, refetchOnWindowFocus: 'always', refetchOnReconnect: true } } });

/** What takes the place of the message box while a session waits for an answer. */
const deck = ({ session, live, pcIdle, focusInput }: DeckProps) =>
  live.question ? <QuestionCard key={live.question.id} id={session.id} question={live.question} />
    : live.approval ? <ApprovalCard key={live.approval.toolId} session={session} approval={live.approval} pcIdle={pcIdle} onDenied={focusInput} />
    : live.offer ? <OfferCard key={live.offer.taskId} id={session.id} offer={live.offer} onHere={focusInput} />
    : live.dialog ? <DialogCard key={live.dialog.id} id={session.id} dialog={live.dialog} onStopped={focusInput} /> : null;

/** One page failing must not take the list, the outbox and the way out with it. */
function Broken() {
  const t = useT(), e = useRouteError();
  console.error(e);
  return <main id="main"><div className="empty" role="alert"><p>{t('app.broken')}</p><Button small onClick={() => location.reload()}>{t('app.reload')}</Button></div></main>;
}
const session = <SplitPage deck={deck} head={s => <Tools s={s} />} aside={s => <><ControlsSheet><Controls s={s} /></ControlsSheet><PaneSheet s={s} /></>} />;

const routes = () => createBrowserRouter([{
  element: <Shell quick={s => <Quick s={s} />} notices={<Banner />} />,
  errorElement: <Broken />,
  children: [
    { path: '/', element: session, errorElement: <Broken /> }, { path: '/s/:id/:pane?', element: session, errorElement: <Broken /> }, { path: '/new-task', element: <NewTask />, errorElement: <Broken /> }, { path: '/settings/:page?', element: <Settings />, errorElement: <Broken /> }, { path: '/schedule', element: <ScheduledTasks />, errorElement: <Broken /> },
    { path: '*', element: <Navigate to="/" replace /> },
  ],
}]);
export function App() {
  const [router] = useState(() => { applyPrefs(); return routes(); });
  return <RouterProvider router={router} />;
}
