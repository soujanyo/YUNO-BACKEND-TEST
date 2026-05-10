package ingestion

import (
	"encoding/csv"
	"fmt"
	"io"
	"strings"

	"github.com/shopspring/decimal"
	"github.com/skytrade/reconciler/internal/config"
	"github.com/skytrade/reconciler/internal/model"
)

// maxCSVRows is the safety limit to prevent memory exhaustion from very large uploads.
const maxCSVRows = 500000

// CSVParser handles CSV-formatted settlement reports (PSP-A).
type CSVParser struct{}

func (p *CSVParser) Parse(reader io.Reader, pspName string, mapping config.PSPMapping) ([]model.SettlementEntry, error) {
	r := csv.NewReader(reader)
	r.TrimLeadingSpace = true

	// Read header row
	headers, err := r.Read()
	if err != nil {
		return nil, fmt.Errorf("read CSV header: %w", err)
	}

	// Trim whitespace from headers
	for i, h := range headers {
		headers[i] = strings.TrimSpace(h)
	}

	var entries []model.SettlementEntry
	lineNum := 1
	for {
		record, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read CSV line %d: %w", lineNum, err)
		}
		lineNum++

		raw := make(map[string]string)
		for i, h := range headers {
			if i < len(record) {
				raw[h] = record[i]
			}
		}

		entry, err := mapToEntry(raw, pspName, mapping)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNum, err)
		}
		entries = append(entries, entry)

		if lineNum > maxCSVRows {
			return nil, fmt.Errorf("CSV file exceeds maximum allowed rows (%d)", maxCSVRows)
		}
	}
	return entries, nil
}

// mapToEntry converts a raw key-value map to a SettlementEntry using the PSP mapping.
func mapToEntry(raw map[string]string, pspName string, mapping config.PSPMapping) (model.SettlementEntry, error) {
	entry := model.SettlementEntry{
		PSPName: pspName,
		RawData: raw,
	}

	for sourceField, targetField := range mapping.FieldMap {
		val := strings.TrimSpace(raw[sourceField])
		if val == "" {
			continue
		}
		switch targetField {
		case "psp_transaction_id":
			entry.PSPTransactionID = val
		case "merchant_reference":
			entry.MerchantReference = val
		case "gross_amount":
			d, err := decimal.NewFromString(val)
			if err != nil {
				return entry, fmt.Errorf("parse gross_amount %q: %w", val, err)
			}
			entry.GrossAmount = d
		case "fee":
			d, err := decimal.NewFromString(val)
			if err != nil {
				return entry, fmt.Errorf("parse fee %q: %w", val, err)
			}
			entry.Fee = d
		case "net_amount":
			d, err := decimal.NewFromString(val)
			if err != nil {
				return entry, fmt.Errorf("parse net_amount %q: %w", val, err)
			}
			entry.NetAmount = d
		case "type":
			entry.Type = normalizeType(val)
		case "status":
			entry.Status = normalizeStatus(val)
		case "settlement_date":
			t, err := parseTimestamp(val, mapping.DateFormat)
			if err != nil {
				return entry, fmt.Errorf("parse settlement_date %q: %w", val, err)
			}
			entry.SettlementDate = t
		case "currency":
			entry.Currency = strings.ToUpper(val)
		}
	}
	return entry, nil
}
