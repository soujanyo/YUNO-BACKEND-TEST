package model

import (
	"time"

	"github.com/shopspring/decimal"
)

// Transaction types
const (
	TxnTypePayment = "payment"
	TxnTypeRefund  = "refund"
)

// Match statuses for reconciliation results
const (
	MatchStatusMatched         = "matched"
	MatchStatusDiscrepancy     = "discrepancy"
	MatchStatusMissingInternal = "missing_internal" // ghost refund
	MatchStatusMissingPSP      = "missing_psp"      // orphaned internal record
	MatchStatusDuplicate       = "duplicate"
)

// Confidence levels for matches
const (
	ConfidenceHigh = "high" // matched by identifier
	ConfidenceLow  = "low"  // matched by fuzzy (amount+currency+timestamp+type)
)

// Transaction represents an entry in SkyTrade's internal ledger.
type Transaction struct {
	ID                string          `json:"internal_id"`
	Type              string          `json:"type"` // "payment" or "refund"
	Amount            decimal.Decimal `json:"amount"`
	Currency          string          `json:"currency"`
	Timestamp         time.Time       `json:"timestamp"`
	CustomerID        string          `json:"customer_id"`
	PSPReference      string          `json:"psp_reference"`       // reference sent to/received from PSP
	OriginalPaymentID string          `json:"original_payment_id"` // for refunds: links to original payment
	Status            string          `json:"status"`
	PSPName           string          `json:"psp_name"` // which PSP processed this
}

// SettlementEntry represents a normalized record from a PSP settlement report.
type SettlementEntry struct {
	PSPName           string          `json:"psp_name"`
	PSPTransactionID  string          `json:"psp_transaction_id"`
	MerchantReference string          `json:"merchant_reference"` // maps to internal PSPReference
	Type              string          `json:"type"`               // "payment" or "refund"
	GrossAmount       decimal.Decimal `json:"gross_amount"`
	Fee               decimal.Decimal `json:"fee"`
	NetAmount         decimal.Decimal `json:"net_amount"`
	Currency          string          `json:"currency"`
	Status            string          `json:"status"`
	SettlementDate    time.Time       `json:"settlement_date"`
	RawData           map[string]string `json:"raw_data,omitempty"` // original fields for debugging
}

// Difference describes a specific field-level mismatch between internal and PSP records.
type Difference struct {
	Field         string `json:"field"`
	InternalValue string `json:"internal_value"`
	PSPValue      string `json:"psp_value"`
	Notes         string `json:"notes,omitempty"`
}

// ReconciliationResult holds the outcome of matching a single transaction.
type ReconciliationResult struct {
	MatchStatus       string           `json:"match_status"`
	Confidence        string           `json:"confidence,omitempty"` // "high" or "low"
	InternalTxn       *Transaction     `json:"internal_transaction,omitempty"`
	PSPEntry          *SettlementEntry `json:"psp_entry,omitempty"`
	Differences       []Difference     `json:"differences,omitempty"`
	AmountDiff        decimal.Decimal  `json:"amount_difference"` // in settlement currency
	Notes             string           `json:"notes,omitempty"`
	RecommendedAction string           `json:"recommended_action,omitempty"`
}

// PSPBreakdown holds stats per PSP.
type PSPBreakdown struct {
	PSPName          string `json:"psp_name"`
	TotalEntries     int    `json:"total_entries"`
	Matched          int    `json:"matched"`
	Discrepancies    int    `json:"discrepancies"`
	MissingInternal  int    `json:"missing_internal"`
	MissingPSP       int    `json:"missing_psp"`
	Duplicates       int    `json:"duplicates"`
}

// TypeBreakdown holds stats per transaction type.
type TypeBreakdown struct {
	Type             string `json:"type"`
	TotalEntries     int    `json:"total_entries"`
	Matched          int    `json:"matched"`
	Discrepancies    int    `json:"discrepancies"`
	MissingInternal  int    `json:"missing_internal"`
	MissingPSP       int    `json:"missing_psp"`
	Duplicates       int    `json:"duplicates"`
}

// Summary holds aggregate reconciliation statistics.
type Summary struct {
	TotalProcessed              int                        `json:"total_processed"`
	MatchedCount                int                        `json:"matched_count"`
	MatchPercentage             float64                    `json:"match_percentage"`
	DiscrepancyCount            int                        `json:"discrepancy_count"`
	MissingInternalCount        int                        `json:"missing_internal_count"`
	MissingPSPCount             int                        `json:"missing_psp_count"`
	DuplicateCount              int                        `json:"duplicate_count"`
	FinancialDiscrepancyByCurrency map[string]decimal.Decimal `json:"financial_discrepancy_by_currency"`
	TotalDiscrepancyUSD         decimal.Decimal            `json:"total_discrepancy_usd"`
	BreakdownByPSP              []PSPBreakdown             `json:"breakdown_by_psp"`
	BreakdownByType             []TypeBreakdown            `json:"breakdown_by_type"`
}

// ReconciliationReport is the full output of a reconciliation run.
type ReconciliationReport struct {
	RunID     int                    `json:"run_id"`
	CreatedAt time.Time              `json:"created_at"`
	Summary   Summary                `json:"summary"`
	Results   []ReconciliationResult `json:"results"`
}
