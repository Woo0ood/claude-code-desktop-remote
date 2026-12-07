import { useState } from 'react';
import { useModels } from '../../api/models';

export function useModelOptions(value: string) {
  const { first, rest } = useModels(), [all, setAll] = useState(false);
  const names = [...new Set([...first, ...(value ? [value] : []), ...(all ? rest : [])])];
  return { names, more: !all && rest.length > 0, setAll };
}
