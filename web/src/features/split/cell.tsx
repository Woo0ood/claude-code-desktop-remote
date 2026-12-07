import { createContext, useContext } from 'react';

type Cell = { key: string; focused: boolean };

export const CellContext = createContext<Cell | null>(null);

export function useCell(): Cell | null {
  return useContext(CellContext);
}
