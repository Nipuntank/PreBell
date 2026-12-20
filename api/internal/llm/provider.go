package llm

import (
	"log/slog"
	"os"
	"strings"
	"sync"
)

// Provider is the AI backend behind *Client. Pick it with AI_PROVIDER=claude|gemini; when unset,
// Claude wins if ANTHROPIC_API_KEY is set, else Gemini if GEMINI_API_KEY is set, else AI is off.
type Provider string

const (
	ProviderClaude Provider = "claude"
	ProviderGemini Provider = "gemini"
)

// Gemini default models (Google AI Studio free tier, verified live 2026-12-04 with a new "AQ." key
// through the Interactions API). Override with GEMINI_MODEL_FAST / GEMINI_MODEL_CHAT in api/.env.
//
//   - Both tiers: Gemini 3.5 Flash-Lite — the only text model that answered for a new free key
//     (gemini-flash-lite-latest is an alias of it). gemini-4-hydrogen, gemini-3.8-flash, 3.7/3.6/3.5-flash
//     and gemini-3.1-flash-lite answered 503 "high demand" on every try; gemini-4-neon answers 429
//     "limit: 0 … on Free Tier"; gemini-2.5-flash / -flash-lite are "no longer available to new users".
//   - A different GEMINI_MODEL_CHAT is tried first and falls back to the fast model on 404 / 503 /
//     "limit: 0" (GEMINI_NO_FALLBACK=1 turns that off).
//   - Web search does not use Google Search grounding by default (not available on the free tier);
//     see websearch.go.
const (
	DefaultGeminiFast = "gemini-3.5-flash-lite"
	DefaultGeminiChat = "gemini-3.5-flash-lite"
)

var warnOnce sync.Once

// KeySet reports whether the provider's API key is in the environment.
func KeySet(p Provider) bool {
	switch p {
	case ProviderClaude:
		return strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")) != ""
	case ProviderGemini:
		return strings.TrimSpace(os.Getenv("GEMINI_API_KEY")) != ""
	}
	return false
}

// ParseProvider maps "claude"/"anthropic"/"gemini"/"google" to a Provider ("" for anything else).
func ParseProvider(s string) Provider {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "claude", "anthropic":
		return ProviderClaude
	case "gemini", "google":
		return ProviderGemini
	}
	return ""
}

// ---- runtime choice (Configuration page) ----
//
// The Configuration page may pick the provider at runtime (stored in analytics_config key 'ai_provider',
// see internal/modules/configuration). It wins over AI_PROVIDER, but only while that provider's key is
// set — otherwise the environment rule below applies, so a removed key can never leave AI pointing at
// a provider that cannot answer. Every llm.New() call (and the shared chat agent, see agent.Setup)
// reads it, so a switch applies to the next AI call without a restart.

var (
	overrideMu sync.RWMutex
	override   Provider
)

// SetProviderOverride sets ("" clears) the runtime provider choice.
func SetProviderOverride(p Provider) {
	overrideMu.Lock()
	override = p
	overrideMu.Unlock()
}

// ProviderOverride is the runtime choice ("" = none; the environment decides).
func ProviderOverride() Provider {
	overrideMu.RLock()
	defer overrideMu.RUnlock()
	return override
}

// EnvProvider is the provider the environment alone picks (AI_PROVIDER + keys), ignoring the override.
func EnvProvider() Provider { return envProvider() }

// ActiveProvider resolves the provider ("" = none configured): the runtime choice when its key is
// set, else the environment (AI_PROVIDER + keys).
func ActiveProvider() Provider {
	if p := ProviderOverride(); p != "" && KeySet(p) {
		return p
	}
	return envProvider()
}

func envProvider() Provider {
	claudeKey := KeySet(ProviderClaude)
	geminiKey := KeySet(ProviderGemini)
	switch p := strings.ToLower(strings.TrimSpace(os.Getenv("AI_PROVIDER"))); p {
	case "claude", "anthropic":
		if claudeKey {
			return ProviderClaude
		}
		return ""
	case "gemini", "google":
		if geminiKey {
			return ProviderGemini
		}
		return ""
	case "":
	default:
		warnOnce.Do(func() { slog.Warn("llm: unknown AI_PROVIDER, choosing by API key", "AI_PROVIDER", p) })
	}
	switch {
	case claudeKey:
		return ProviderClaude
	case geminiKey:
		return ProviderGemini
	}
	return ""
}

// GeminiModels are the real Gemini model ids behind the tiers.
type GeminiModels struct {
	Fast, Chat string
}

// GeminiModelsFromEnv returns the defaults with GEMINI_MODEL_* overrides applied.
func GeminiModelsFromEnv() GeminiModels {
	env := func(k, d string) string {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
		return d
	}
	return GeminiModels{
		Fast: env("GEMINI_MODEL_FAST", DefaultGeminiFast),
		Chat: env("GEMINI_MODEL_CHAT", DefaultGeminiChat),
	}
}

// resolve maps a tier name (ModelFast / ModelChat) to a Gemini model id. A caller passing a real
// gemini-* id keeps it; anything else (e.g. another Claude id) gets the chat model.
func (m GeminiModels) resolve(tier string) string {
	switch {
	case tier == ModelFast:
		return m.Fast
	case tier == ModelChat:
		return m.Chat
	case strings.HasPrefix(tier, "gemini"):
		return tier
	}
	return m.Chat
}

// IsGeminiModel reports whether a model id is a Gemini model (used for cost and quota accounting).
func IsGeminiModel(model string) bool { return strings.HasPrefix(model, "gemini") }
