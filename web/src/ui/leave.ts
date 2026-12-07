/** Leaving the app's own pages, in one place. */
export const leave = { to: (path: string): void => { location.assign(path); }, reload: (): void => { location.reload(); } };
