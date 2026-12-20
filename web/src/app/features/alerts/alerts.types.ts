/** Alerts and alert-rule shapes (Go: internal/httpapi/phase3_api.go). */
export interface AlertItem {
  id: number;
  kind: string;
  severity: 'critical' | 'normal' | 'digest';
  status: 'queued' | 'sent' | 'muted' | 'failed' | 'digested';
  statusReason: string | null;
  title: string;
  lines: string[];
  message: string;
  symbol: string | null;
  schemeCode: number | null;
  url?: string;
  createdAt: string;
  sentAt: string | null;
  attempts: number;
  lastError: string | null;
}

export interface AlertRule {
  id: number;
  kind: string;
  symbol: string | null;
  name: string | null;
  schemeCode: number | null;
  params: Record<string, unknown>;
  severity: string;
  active: boolean;
  isDefault: boolean;
  createdAt: string;
}

export interface RulesResponse {
  defaults: AlertRule[];
  rules: AlertRule[];
  mutes: AlertRule[];
}

export const STATUS_LABEL: Record<string, string> = {
  queued: 'Waiting',
  sent: 'Sent',
  muted: 'Muted',
  failed: 'Failed',
  digested: 'In brief',
};

export const REASON_LABEL: Record<string, string> = {
  quiet_hours: 'quiet hours',
  daily_cap: 'daily cap reached',
  muted: 'alerts paused',
  muted_symbol: 'symbol muted',
  routing_brief: 'set to brief',
  routing_off: 'turned off',
  digest: 'digest item',
  not_linked: 'Telegram not connected',
  channel_off: 'Telegram alerts off',
  expired: 'waited over 24 h',
  retry: 'retrying',
  send_failed: 'Telegram refused it',
};
