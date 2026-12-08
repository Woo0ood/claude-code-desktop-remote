import { call } from '../api/http';

export const adminPath = '/api/admin';

/** POSTs to the admin API with a fresh CSRF token. */
export async function write<T>(path: string, body: unknown): Promise<T> {
  const { token } = await call<{ token: string }>(adminPath + '/csrf');
  return call<T>(adminPath + path, { body, headers: { 'X-CCDR-CSRF': token } });
}

export const read = <T>(path: string) => ({ signal }: { signal: AbortSignal }) => call<T>(adminPath + path, { signal });

export type Backend = 'desktop' | 'cli';
export type MissingCLI = 'path' | 'path-search';
export type BackendStatus = {
  active: Backend;
  lock?: '--backend' | 'CCDR_BACKEND';
  desktopSupported: boolean;
  desktop?: CDPStatus;
  cli: { command: string; connected: boolean; version?: string; missing?: MissingCLI };
};

export type Overview = {
  version: string;
  backend: Backend;
  startedAt: number;
  uptimeSeconds: number;
  phoneAddr: string;
  publicUrl: string;
  claude: { port: number; command?: string; connected: boolean; version?: string; known: boolean; error?: string; missing?: MissingCLI };
  devices: { total: number; online: number };
  sessions: { running: number; awaiting: number; error?: boolean };
};

export type Folder = { name: string; cwd: string; count: number; running: number; awaiting: number; lastActivityAt: number; scratch?: boolean };
export type Sessions = { folders: Folder[]; running: number; awaiting: number };

export type AdminDevice = {
  id: string; name: string; via: string; from: string;
  createdAt: string; lastSeenAt: string; online: boolean; push: number;
};

export type NewSession = { model: string; effort: string; instructions: string };
export type Notifications = { enabled: boolean; awaiting: boolean; done: boolean };
export type CLISettings = { command: string; idleMinutes: number; importSdkSessions: boolean; autoContinue: boolean };
export type Settings = {
  settingsPath: string;
  publicUrl: string; idleGateSeconds: number; notifications: Notifications; newSession: NewSession; models: string[];
  cli: CLISettings; cliCommandLocked: boolean; cliResumeOffReason?: 'off_by_org' | 'off_by_own_settings';
};
export type SettingsPatch = {
  publicUrl?: string; idleGateSeconds?: number; notifications?: Partial<Notifications>; newSession?: NewSession;
  cli?: Partial<CLISettings>;
};

export type CDPStatus = { port: number; connected: boolean; version?: string; error?: string };
export type LogLine = { at: string; level: 'info' | 'warn' | 'error'; text: string };

export const keys = {
  overview: ['admin', 'overview'],
  sessions: ['admin', 'sessions'],
  devices: ['admin', 'devices'],
  settings: ['admin', 'settings'],
  backend: ['admin', 'backend'],
  cdp: ['admin', 'cdp'],
  password: ['admin', 'pair-password'],
  logs: (level: string, q: string) => ['admin', 'logs', level, q],
};
