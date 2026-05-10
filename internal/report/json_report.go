package report

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/skytrade/reconciler/internal/model"
)

// WriteJSON writes the full reconciliation report as formatted JSON to a file.
func WriteJSON(report *model.ReconciliationReport, path string) error {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal report: %w", err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("write JSON report: %w", err)
	}
	return nil
}

// ToJSON returns the report as formatted JSON bytes.
func ToJSON(report *model.ReconciliationReport) ([]byte, error) {
	return json.MarshalIndent(report, "", "  ")
}
