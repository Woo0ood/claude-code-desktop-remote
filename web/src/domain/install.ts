import { create } from 'zustand';

type Prompt = Event & { prompt(): Promise<unknown>; userChoice: Promise<{ outcome: string }> };
/** The browser's own offer to install, kept until the button is pressed. Only some browsers make one; an iPhone never does. */
export const offer = create<{ now: Prompt | null }>(() => ({ now: null }));
window.addEventListener('beforeinstallprompt', e => { e.preventDefault(); offer.setState({ now: e as Prompt }); });
window.addEventListener('appinstalled', () => offer.setState({ now: null }));

export const installed = (): boolean => matchMedia('(display-mode: standalone)').matches || (navigator as { standalone?: boolean }).standalone === true;
export const iPhone = (): boolean => /iPhone|iPad|iPod/.test(navigator.userAgent) || (/Macintosh/.test(navigator.userAgent) && navigator.maxTouchPoints > 1);
