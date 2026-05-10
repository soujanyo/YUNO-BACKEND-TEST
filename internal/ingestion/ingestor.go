package ingestion

import (
	"fmt"
	"os"
	"strings"

	"github.com/skytrade/reconciler/internal/config"
	"github.com/skytrade/reconciler/internal/model"
)

// Ingestor orchestrates loading data from files using the appropriate parsers.
type Ingestor struct {
	cfg *config.MatchingConfig
}

// NewIngestor creates a new Ingestor with the given config.
func NewIngestor(cfg *config.MatchingConfig) *Ingestor {
	return &Ingestor{cfg: cfg}
}

// LoadLedger reads and parses the internal ledger file.
func (ing *Ingestor) LoadLedger(path string) ([]model.Transaction, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open ledger %s: %w", path, err)
	}
	defer f.Close()

	parser := &LedgerParser{}
	return parser.Parse(f)
}

// LoadSettlement reads and parses a PSP settlement report.
// It auto-detects the format from the PSP mapping configuration.
func (ing *Ingestor) LoadSettlement(path string, pspName string) ([]model.SettlementEntry, error) {
	mapping, ok := ing.cfg.PSPMappings[pspName]
	if !ok {
		return nil, fmt.Errorf("no mapping found for PSP %q", pspName)
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open settlement %s: %w", path, err)
	}
	defer f.Close()

	var parser Parser
	format := strings.ToLower(mapping.Format)
	if format == "" {
		// Auto-detect from file extension
		format = detectFormat(path)
	}

	switch format {
	case "csv":
		parser = &CSVParser{}
	case "json":
		parser = &JSONParser{}
	case "xml":
		parser = &XMLParser{}
	default:
		return nil, fmt.Errorf("unsupported format %q for PSP %s", format, pspName)
	}

	return parser.Parse(f, pspName, mapping)
}

func detectFormat(path string) string {
	lower := strings.ToLower(path)
	switch {
	case strings.HasSuffix(lower, ".csv"):
		return "csv"
	case strings.HasSuffix(lower, ".json"):
		return "json"
	case strings.HasSuffix(lower, ".xml"):
		return "xml"
	default:
		return ""
	}
}
