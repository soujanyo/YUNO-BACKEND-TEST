package ingestion

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/skytrade/reconciler/internal/config"
	"github.com/skytrade/reconciler/internal/model"
)

// JSONParser handles JSON-formatted settlement reports (PSP-B).
type JSONParser struct{}

func (p *JSONParser) Parse(reader io.Reader, pspName string, mapping config.PSPMapping) ([]model.SettlementEntry, error) {
	var records []map[string]interface{}
	if err := json.NewDecoder(reader).Decode(&records); err != nil {
		return nil, fmt.Errorf("decode JSON: %w", err)
	}

	var entries []model.SettlementEntry
	for i, record := range records {
		// Convert all values to strings for uniform mapping
		raw := make(map[string]string)
		for k, v := range record {
			raw[k] = fmt.Sprintf("%v", v)
		}

		entry, err := mapToEntry(raw, pspName, mapping)
		if err != nil {
			return nil, fmt.Errorf("record %d: %w", i, err)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}
