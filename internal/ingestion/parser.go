package ingestion

import (
	"io"

	"github.com/skytrade/reconciler/internal/config"
	"github.com/skytrade/reconciler/internal/model"
)

// Parser defines the interface for parsing settlement reports of different formats.
type Parser interface {
	Parse(reader io.Reader, pspName string, mapping config.PSPMapping) ([]model.SettlementEntry, error)
}
