const [id, taskId, choice] = arguments;
return (async function () {
  const sessions = window['claude.web']?.LocalSessions;
  if (typeof sessions?.acceptSideSessionOffer !== 'function') return 'no-accept';
  if (typeof sessions.popBackgroundTaskSuggestionById !== 'function') return 'no-pop';
  if (typeof sessions.getSession !== 'function') return 'no-read';
  if (choice === 'mute' && typeof sessions.muteSideSessionOffers !== 'function') return 'no-mute';

  let session;
  try {
    session = await sessions.getSession(id);
  } catch {
    return 'unreadable';
  }
  if (!session) return 'unreadable';
  const offer = (session.backgroundTaskSuggestions || []).find(c => c && c.id === taskId);
  if (!offer || offer.offer !== true || offer.accepted === true || offer.briefFilled === true) return 'changed';

  try {
    // The card's choices in Claude Desktop: "New session" opens it on this computer, "Do it here" keeps the work in this session,
    // and "Don't ask again" keeps it here and stops further offers in this session.
    if (choice === 'mute') {
      await sessions.muteSideSessionOffers(id);
      return 'submitted';
    }
    const ok = choice === 'new'
      ? await sessions.acceptSideSessionOffer(id, taskId, { target: 'local' })
      : await sessions.popBackgroundTaskSuggestionById(id, taskId, false);
    return ok === false ? 'changed' : 'submitted';
  } catch {
    return 'response-error';
  }
})();
