/** GET /api/configuration (Go: internal/modules/configuration). Secrets never come down: only set / not set. */
export interface EnvVar { name: string; set: boolean }

export interface TelegramLive {
  at: string;
  bot: { ok: boolean; username?: string; error?: string };
  webhook: {
    set: boolean;
    host?: string;
    pendingUpdates: number;
    lastError?: string;
    lastErrorAt?: string;
    reachable: boolean | null;
    error?: string;
  } | null;
}

export interface TelegramConfig {
  configured: boolean;
  botUsername: string;
  linked: boolean;
  linkedAt: string | null;
  delivery: boolean; // notification_channel.enabled
  webhookSecretSet: boolean;
  publicApiUrlSet: boolean;
  adminChatSet: boolean;
  adminIsYou: boolean;
  env: EnvVar[];
  live: TelegramLive | null;
}

export type ProviderId = 'gemini' | 'claude';

export interface AiProvider {
  id: ProviderId;
  label: string;
  vendor: string;
  keyVar: string;
  keySet: boolean;
  active: boolean;
  fastModel: string;
  chatModel: string;
  quotaExhausted: string[];
  note: string;
}

export interface AiConfig {
  active: ProviderId | '';
  override: ProviderId | '';
  envChoice: ProviderId | '';
  source: 'page' | 'env' | 'auto';
  overrideIgnored: boolean;
  providers: AiProvider[];
  geminiRpm: number;
  usage: {
    calls: number;
    costUsd: number;
    byPurpose: { purpose: string; label: string; calls: number; costUsd: number }[];
    caps: { group: string; label: string; used: number; cap: number }[];
    searches: { used: number; cap: number };
  } | null;
}

export interface MarketConfig {
  configured: boolean;
  partial: boolean;
  env: EnvVar[];
  lastRun: { status: string; at: string; error?: string } | null;
  lastQuoteAt: string | null;
}

export interface EmailConfig {
  mode: 'smtp' | 'mailpit';
  local: boolean;
  from: string;
  env: EnvVar[];
}

export interface ConfigurationResponse {
  canConfigure: boolean;
  adminsSet: boolean;
  telegram: TelegramConfig;
  ai: AiConfig;
  market: MarketConfig;
  email: EmailConfig;
}

/** Status chip on every integration card. */
export type IntegrationStatus = 'connected' | 'not_connected' | 'not_configured' | 'error' | 'warning';
