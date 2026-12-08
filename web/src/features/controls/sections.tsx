import type { ComponentType } from 'react';
import type { SlimSession } from '../../api/types';
import { ConnectorsSection } from '../mcp/mcp';
import { ArtifactsSection, LoopsSection } from './published';

/** Parts that come after the session's folder: less often needed. */
export const LATER: ComponentType<{ s: SlimSession }>[] = [
  ConnectorsSection,
  LoopsSection,
  ArtifactsSection,
];
export const Later = ({ s }: { s: SlimSession }) => <>{LATER.map((C, i) => <C key={i} s={s} />)}</>;
