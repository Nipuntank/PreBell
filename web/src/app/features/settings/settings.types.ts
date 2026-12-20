/** Notification, Telegram and threshold settings shapes (Go: internal/httpapi/phase3_api.go). */
export interface TelegramState {
  configured: boolean; // bot token set on the server
  botUsername: string;
  webhook: boolean;
  linked: boolean;
  linkedAt: string | null;
}

export interface ChannelSettings {
  enabled: boolean;
  quietFrom: string; // "22:30"
  quietTo: string;
  dailyCap: number;
  mutedUntil: string | null;
  criticalInQuiet: boolean;
  morningBrief: boolean;
  eveningBrief: boolean;
  routing: Record<string, 'instant' | 'brief' | 'off'>;
}

export interface Thresholds {
  holdingNormalPct: number;
  holdingCriticalPct: number;
  starredPct: number;
  portfolioPct: number;
  navDropPct: number;
  metalPct: number;
}

export interface AlertKind {
  kind: string;
  label: string;
  severity: string;
}

export interface SettingsResponse {
  telegram: TelegramState;
  channel: ChannelSettings;
  thresholds: Thresholds;
  enabled: Record<string, boolean>;
  kinds: AlertKind[];
}

export interface LinkCode {
  code: string;
  expiresAt: string;
  configured: boolean;
  botUsername: string;
  deepLink: string | null;
  command: string;
}
