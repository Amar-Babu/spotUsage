package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// ConfigManager handles configuration persistence in the key/value config table.
type ConfigManager struct {
	db *sql.DB
}

// NewConfigManager creates a new configuration manager
func NewConfigManager(db *sql.DB) *ConfigManager {
	return &ConfigManager{db: db}
}

// defaultConfig returns the configuration used until the user overrides it.
// Token limits default to 0 (unconfigured) deliberately — see the Config
// doc comment in types.go for why we refuse to guess them.
func defaultConfig() *Config {
	return &Config{
		SessionThresholdPercentage:     75.0,
		WeeklyThresholdPercentage:      75.0,
		RefreshIntervalSeconds:         600, // 10 minutes
		GatewayEnabled:                 true,
		GatewayPort:                    8080,
		APIPort:                        8000,
		ModelMappings:                  make(map[string]string),
		NotificationFreq:               5,
		CronDurableResumeEnabled:       false,
		GatewayAuthRequired:            false,
		MaxActiveGatewayTokens:         0,
		SessionThresholdEnabled:        true,
		WeeklyThresholdEnabled:         true,
		AutoDispatchEnabled:            false,
		AutoDispatchMinHeadroom:        20.0,
		Providers:                      make(map[string]ProviderConfig),
		ModelRoutes:                    make(map[string]ModelRoute),
		GatewayMaxRetries:              2,
		CircuitBreakerFailureThreshold: 5,
		CircuitBreakerCooldownSeconds:  30,
		CacheEnabled:                   false,
		CacheTTLSeconds:                300,
		CacheSemanticEnabled:           false,
		CacheSemanticThreshold:         0.95,
		DailyBudgetUSD:                 0,
		DailyBudgetEnforcement:         "warn",
		RateLimitPerProviderRPM:        make(map[string]int),
		RateLimitPerModelRPM:           make(map[string]int),
		MultiTenancyEnabled:            false,
	}
}

func (cm *ConfigManager) getString(key string) (string, bool) {
	var v sql.NullString
	err := cm.db.QueryRow("SELECT value FROM config WHERE key = ?", key).Scan(&v)
	return v.String, err == nil && v.Valid
}

func (cm *ConfigManager) getFloat(key string, out *float64) {
	if s, ok := cm.getString(key); ok {
		var f float64
		if _, err := fmt.Sscan(s, &f); err == nil {
			*out = f
		}
	}
}

func (cm *ConfigManager) getInt64(key string, out *int64) {
	if s, ok := cm.getString(key); ok {
		var i int64
		if _, err := fmt.Sscan(s, &i); err == nil {
			*out = i
		}
	}
}

func (cm *ConfigManager) getInt(key string, out *int) {
	if s, ok := cm.getString(key); ok {
		var i int
		if _, err := fmt.Sscan(s, &i); err == nil {
			*out = i
		}
	}
}

func (cm *ConfigManager) getBool(key string, out *bool) {
	if s, ok := cm.getString(key); ok {
		*out = s == "1"
	}
}

// LoadConfig retrieves the current configuration from the database,
// falling back to defaults for anything not yet set.
func (cm *ConfigManager) LoadConfig() (*Config, error) {
	config := defaultConfig()

	cm.getFloat("session_threshold_percentage", &config.SessionThresholdPercentage)
	cm.getInt64("session_token_limit", &config.SessionTokenLimit)
	cm.getFloat("weekly_threshold_percentage", &config.WeeklyThresholdPercentage)
	cm.getInt64("weekly_token_limit", &config.WeeklyTokenLimit)
	cm.getInt("refresh_interval_seconds", &config.RefreshIntervalSeconds)
	cm.getBool("gateway_enabled", &config.GatewayEnabled)
	cm.getBool("cron_durable_resume_enabled", &config.CronDurableResumeEnabled)
	cm.getBool("gateway_auth_required", &config.GatewayAuthRequired)
	cm.getInt("max_active_gateway_tokens", &config.MaxActiveGatewayTokens)
	cm.getInt("notification_freq", &config.NotificationFreq)
	cm.getBool("auto_resume_sessions_enabled", &config.AutoResumeSessionsEnabled)
	cm.getBool("auto_dispatch_enabled", &config.AutoDispatchEnabled)
	cm.getFloat("auto_dispatch_min_headroom", &config.AutoDispatchMinHeadroom)
	cm.getBool("session_threshold_enabled", &config.SessionThresholdEnabled)
	cm.getBool("weekly_threshold_enabled", &config.WeeklyThresholdEnabled)
	cm.getInt("gateway_max_retries", &config.GatewayMaxRetries)
	cm.getInt("circuit_breaker_failure_threshold", &config.CircuitBreakerFailureThreshold)
	cm.getInt("circuit_breaker_cooldown_seconds", &config.CircuitBreakerCooldownSeconds)
	cm.getBool("cache_enabled", &config.CacheEnabled)
	cm.getInt("cache_ttl_seconds", &config.CacheTTLSeconds)
	cm.getBool("cache_semantic_enabled", &config.CacheSemanticEnabled)
	cm.getFloat("cache_semantic_threshold", &config.CacheSemanticThreshold)
	cm.getFloat("daily_budget_usd", &config.DailyBudgetUSD)
	if s, ok := cm.getString("daily_budget_enforcement"); ok && s != "" {
		config.DailyBudgetEnforcement = s
	}
	if s, ok := cm.getString("rate_limit_per_provider_rpm"); ok {
		_ = json.Unmarshal([]byte(s), &config.RateLimitPerProviderRPM)
	}
	if s, ok := cm.getString("rate_limit_per_model_rpm"); ok {
		_ = json.Unmarshal([]byte(s), &config.RateLimitPerModelRPM)
	}
	cm.getBool("multi_tenancy_enabled", &config.MultiTenancyEnabled)

	if mappingsJSON, ok := cm.getString("model_mappings"); ok {
		_ = json.Unmarshal([]byte(mappingsJSON), &config.ModelMappings)
	}
	if providersJSON, ok := cm.getString("providers"); ok {
		_ = json.Unmarshal([]byte(providersJSON), &config.Providers)
	}
	if routesJSON, ok := cm.getString("model_routes"); ok {
		_ = json.Unmarshal([]byte(routesJSON), &config.ModelRoutes)
	}

	config.LastUpdated = time.Now()
	return config, nil
}

// SaveConfig persists configuration to the database.
func (cm *ConfigManager) SaveConfig(config *Config) error {
	tx, err := cm.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	mappingsJSON, _ := json.Marshal(config.ModelMappings)
	providersJSON, _ := json.Marshal(config.Providers)
	routesJSON, _ := json.Marshal(config.ModelRoutes)
	rateLimitProviderJSON, _ := json.Marshal(config.RateLimitPerProviderRPM)
	rateLimitModelJSON, _ := json.Marshal(config.RateLimitPerModelRPM)

	gatewayEnabled := 0
	if config.GatewayEnabled {
		gatewayEnabled = 1
	}
	cacheEnabled := 0
	if config.CacheEnabled {
		cacheEnabled = 1
	}
	cacheSemanticEnabled := 0
	if config.CacheSemanticEnabled {
		cacheSemanticEnabled = 1
	}
	multiTenancyEnabled := 0
	if config.MultiTenancyEnabled {
		multiTenancyEnabled = 1
	}
	cronDurableResumeEnabled := 0
	if config.CronDurableResumeEnabled {
		cronDurableResumeEnabled = 1
	}
	gatewayAuthRequired := 0
	if config.GatewayAuthRequired {
		gatewayAuthRequired = 1
	}
	autoResumeSessionsEnabled := 0
	if config.AutoResumeSessionsEnabled {
		autoResumeSessionsEnabled = 1
	}
	autoDispatchEnabled := 0
	if config.AutoDispatchEnabled {
		autoDispatchEnabled = 1
	}
	sessionThresholdEnabled := 0
	if config.SessionThresholdEnabled {
		sessionThresholdEnabled = 1
	}
	weeklyThresholdEnabled := 0
	if config.WeeklyThresholdEnabled {
		weeklyThresholdEnabled = 1
	}

	rows := map[string]interface{}{
		"session_threshold_percentage":      config.SessionThresholdPercentage,
		"session_token_limit":               config.SessionTokenLimit,
		"weekly_threshold_percentage":       config.WeeklyThresholdPercentage,
		"weekly_token_limit":                config.WeeklyTokenLimit,
		"refresh_interval_seconds":          config.RefreshIntervalSeconds,
		"gateway_enabled":                   gatewayEnabled,
		"cron_durable_resume_enabled":       cronDurableResumeEnabled,
		"gateway_auth_required":             gatewayAuthRequired,
		"max_active_gateway_tokens":         config.MaxActiveGatewayTokens,
		"notification_freq":                 config.NotificationFreq,
		"model_mappings":                    string(mappingsJSON),
		"providers":                         string(providersJSON),
		"model_routes":                      string(routesJSON),
		"gateway_max_retries":               config.GatewayMaxRetries,
		"circuit_breaker_failure_threshold": config.CircuitBreakerFailureThreshold,
		"circuit_breaker_cooldown_seconds":  config.CircuitBreakerCooldownSeconds,
		"cache_enabled":                     cacheEnabled,
		"cache_ttl_seconds":                 config.CacheTTLSeconds,
		"cache_semantic_enabled":            cacheSemanticEnabled,
		"cache_semantic_threshold":          config.CacheSemanticThreshold,
		"daily_budget_usd":                  config.DailyBudgetUSD,
		"daily_budget_enforcement":          config.DailyBudgetEnforcement,
		"rate_limit_per_provider_rpm":       string(rateLimitProviderJSON),
		"rate_limit_per_model_rpm":          string(rateLimitModelJSON),
		"multi_tenancy_enabled":             multiTenancyEnabled,
		"auto_resume_sessions_enabled":      autoResumeSessionsEnabled,
		"auto_dispatch_enabled":             autoDispatchEnabled,
		"auto_dispatch_min_headroom":        config.AutoDispatchMinHeadroom,
		"session_threshold_enabled":         sessionThresholdEnabled,
		"weekly_threshold_enabled":          weeklyThresholdEnabled,
	}

	for key, value := range rows {
		if _, err := tx.Exec(
			"INSERT OR REPLACE INTO config (key, value, updated_at) VALUES (?, ?, ?)",
			key, value, time.Now(),
		); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// UpdateModelMapping adds or updates a single model mapping.
func (cm *ConfigManager) UpdateModelMapping(exposedModel string, claudeModel string) error {
	config, err := cm.LoadConfig()
	if err != nil {
		return err
	}
	config.ModelMappings[exposedModel] = claudeModel
	return cm.SaveConfig(config)
}

// RemoveModelMapping removes a model mapping.
func (cm *ConfigManager) RemoveModelMapping(exposedModel string) error {
	config, err := cm.LoadConfig()
	if err != nil {
		return err
	}
	delete(config.ModelMappings, exposedModel)
	return cm.SaveConfig(config)
}

// UpdateProvider adds or updates a single provider configuration.
func (cm *ConfigManager) UpdateProvider(providerID string, pc ProviderConfig) error {
	config, err := cm.LoadConfig()
	if err != nil {
		return err
	}
	config.Providers[providerID] = pc
	return cm.SaveConfig(config)
}

// RemoveProvider removes a provider configuration.
func (cm *ConfigManager) RemoveProvider(providerID string) error {
	config, err := cm.LoadConfig()
	if err != nil {
		return err
	}
	delete(config.Providers, providerID)
	return cm.SaveConfig(config)
}

// UpdateModelRoute adds or updates a single exposed-model -> provider route.
func (cm *ConfigManager) UpdateModelRoute(exposedModel string, route ModelRoute) error {
	config, err := cm.LoadConfig()
	if err != nil {
		return err
	}
	config.ModelRoutes[exposedModel] = route
	return cm.SaveConfig(config)
}

// RemoveModelRoute removes an exposed-model route.
func (cm *ConfigManager) RemoveModelRoute(exposedModel string) error {
	config, err := cm.LoadConfig()
	if err != nil {
		return err
	}
	delete(config.ModelRoutes, exposedModel)
	return cm.SaveConfig(config)
}
