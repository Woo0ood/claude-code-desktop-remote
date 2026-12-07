import { createContext, useCallback, useContext, useState } from 'react';
import { createStore, useStore, type StoreApi } from 'zustand';
import { fit, SIDE_MIN } from '../../domain/side';

const unmeasured = createStore(() => 0);
export const CellWidth = createContext<StoreApi<number> | null>(null);

export function useCellWidth() {
  const [width] = useState(() => createStore(() => 0));
  const measure = useCallback((element: HTMLDivElement | null) => {
    if (!element) return;
    width.setState(element.getBoundingClientRect().width);
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(([entry]) => {
      if (entry) width.setState(entry.contentRect.width);
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, [width]);
  return { width, measure };
}

export const usePaneWidth = () => useStore(useContext(CellWidth) ?? unmeasured);
export const usePaneDocked = () => useStore(useContext(CellWidth) ?? unmeasured, width => fit(width, SIDE_MIN).docked);
