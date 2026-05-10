package ingestion

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/shopspring/decimal"
	"github.com/skytrade/reconciler/internal/model"
)

// LedgerParser parses SkyTrade's internal ledger (JSON format).
type LedgerParser struct{}

// ledgerRecord is the JSON structure of the internal ledger file.
type ledgerRecord struct {
	ID                string `json:"internal_id"`
	Type              string `json:"type"`
	Amount            string `json:"amount"`
	Currency          string `json:"currency"`
	Timestamp         string `json:"timestamp"`
	CustomerID        string `json:"customer_id"`
	PSPReference      string `json:"psp_reference"`
	OriginalPaymentID string `json:"original_payment_id"`
	Status            string `json:"status"`
	PSPName           string `json:"psp_name"`
}

func (p *LedgerParser) Parse(reader io.Reader) ([]model.Transaction, error) {
	var records []ledgerRecord
	if err := json.NewDecoder(reader).Decode(&records); err != nil {
		return nil, fmt.Errorf("decode ledger JSON: %w", err)
	}

	var txns []model.Transaction
	for i, r := range records {
		amount, err := decimal.NewFromString(r.Amount)
		if err != nil {
			return nil, fmt.Errorf("record %d: parse amount %q: %w", i, r.Amount, err)
		}

		ts, err := parseTimestamp(r.Timestamp, "2006-01-02T15:04:05Z")
		if err != nil {
			// Try alternate format
			ts, err = parseTimestamp(r.Timestamp, "2006-01-02 15:04:05")
			if err != nil {
				return nil, fmt.Errorf("record %d: parse timestamp %q: %w", i, r.Timestamp, err)
			}
		}

		txns = append(txns, model.Transaction{
			ID:                r.ID,
			Type:              normalizeType(r.Type),
			Amount:            amount,
			Currency:          r.Currency,
			Timestamp:         ts,
			CustomerID:        r.CustomerID,
			PSPReference:      r.PSPReference,
			OriginalPaymentID: r.OriginalPaymentID,
			Status:            normalizeStatus(r.Status),
			PSPName:           r.PSPName,
		})
	}
	return txns, nil
}
