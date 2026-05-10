package config

import (
	"encoding/json"
	"os"

	"gopkg.in/yaml.v3"
)

// MatchingConfig holds all configurable reconciliation parameters.
type MatchingConfig struct {
	// AmountThresholdAbsolute: max allowed absolute difference (in settlement currency)
	AmountThresholdAbsolute float64 `yaml:"amount_threshold_absolute" json:"amount_threshold_absolute"`
	// AmountThresholdPercent: max allowed percentage difference
	AmountThresholdPercent float64 `yaml:"amount_threshold_percent" json:"amount_threshold_percent"`
	// TimestampToleranceHours: max hours difference for timestamp matching
	TimestampToleranceHours int `yaml:"timestamp_tolerance_hours" json:"timestamp_tolerance_hours"`
	// NormalizeCurrency: currency used for aggregating discrepancies
	NormalizeCurrency string `yaml:"normalize_currency" json:"normalize_currency"`
	// EnableFuzzyMatching: enable Pass 4b fallback matching
	EnableFuzzyMatching bool `yaml:"enable_fuzzy_matching" json:"enable_fuzzy_matching"`
	// PSPMappings: per-PSP field mappings and settings
	PSPMappings map[string]PSPMapping `yaml:"psp_mappings" json:"psp_mappings"`
}

// DefaultMatchingConfig returns sensible defaults for SkyTrade.
func DefaultMatchingConfig() *MatchingConfig {
	return &MatchingConfig{
		AmountThresholdAbsolute: 0.50,
		AmountThresholdPercent:  1.0,
		TimestampToleranceHours: 48,
		NormalizeCurrency:       "USD",
		EnableFuzzyMatching:     true,
		PSPMappings:             DefaultPSPMappings(),
	}
}

// LoadFromYAML reads a config from a YAML file. Fields not specified use defaults.
func LoadFromYAML(path string) (*MatchingConfig, error) {
	cfg := DefaultMatchingConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, err
	}
	// Ensure PSP mappings have defaults if not overridden
	if cfg.PSPMappings == nil {
		cfg.PSPMappings = DefaultPSPMappings()
	}
	return cfg, nil
}

// LoadFromJSON reads a config from a JSON file.
func LoadFromJSON(path string) (*MatchingConfig, error) {
	cfg := DefaultMatchingConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}
