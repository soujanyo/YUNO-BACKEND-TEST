package engine

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/skytrade/reconciler/internal/config"
	"github.com/skytrade/reconciler/internal/currency"
	"github.com/skytrade/reconciler/internal/model"
)

// helper to create a decimal from a float
func d(v float64) decimal.Decimal { return decimal.NewFromFloat(v) }

// base time for tests
var t0 = time.Date(2025, 1, 15, 10, 0, 0, 0, time.UTC)

func defaultCfg() *config.MatchingConfig {
	return &config.MatchingConfig{
		AmountThresholdAbsolute: 0.50,
		AmountThresholdPercent:  1.0,
		TimestampToleranceHours: 48,
		NormalizeCurrency:       "USD",
		EnableFuzzyMatching:     true,
		PSPMappings:             config.DefaultPSPMappings(),
	}
}

func newReconciler(cfg *config.MatchingConfig) *Reconciler {
	return NewReconciler(cfg, currency.NewStaticRateProvider())
}

func TestPerfectMatch(t *testing.T) {
	cfg := defaultCfg()
	rec := newReconciler(cfg)

	txns := []model.Transaction{{
		ID: "TXN-001", Type: model.TxnTypePayment, Amount: d(100.00),
		Currency: "SGD", Timestamp: t0, PSPReference: "REF-001", PSPName: "PSP-A",
	}}
	settlements := []model.SettlementEntry{{
		PSPName: "PSP-A", PSPTransactionID: "PSP-TXN-001",
		MerchantReference: "REF-001", Type: model.TxnTypePayment,
		GrossAmount: d(100.00), NetAmount: d(97.00), Fee: d(3.00),
		Currency: "SGD", SettlementDate: t0.Add(2 * time.Hour),
	}}

	results := rec.Reconcile(txns, settlements)

	matched := filterByStatus(results, model.MatchStatusMatched)
	if len(matched) != 1 {
		t.Fatalf("expected 1 matched result, got %d", len(matched))
	}
	if matched[0].Confidence != model.ConfidenceHigh {
		t.Errorf("expected high confidence, got %q", matched[0].Confidence)
	}
	if !matched[0].AmountDiff.IsZero() {
		t.Errorf("expected zero amount diff, got %s", matched[0].AmountDiff)
	}
}

func TestAmountDiscrepancy(t *testing.T) {
	cfg := defaultCfg()
	rec := newReconciler(cfg)

	txns := []model.Transaction{{
		ID: "TXN-001", Type: model.TxnTypePayment, Amount: d(100.00),
		Currency: "SGD", Timestamp: t0, PSPReference: "REF-001", PSPName: "PSP-A",
	}}
	settlements := []model.SettlementEntry{{
		PSPName: "PSP-A", PSPTransactionID: "PSP-TXN-001",
		MerchantReference: "REF-001", Type: model.TxnTypePayment,
		GrossAmount: d(115.00), NetAmount: d(112.00), Fee: d(3.00),
		Currency: "SGD", SettlementDate: t0.Add(1 * time.Hour),
	}}

	results := rec.Reconcile(txns, settlements)

	discrep := filterByStatus(results, model.MatchStatusDiscrepancy)
	if len(discrep) != 1 {
		t.Fatalf("expected 1 discrepancy, got %d", len(discrep))
	}
	if !discrep[0].AmountDiff.Equal(d(15.00)) {
		t.Errorf("expected amount diff 15.00, got %s", discrep[0].AmountDiff)
	}
}

func TestGhostRefund(t *testing.T) {
	cfg := defaultCfg()
	rec := newReconciler(cfg)

	// No internal transactions, but PSP reports a refund
	txns := []model.Transaction{}
	settlements := []model.SettlementEntry{{
		PSPName: "PSP-B", PSPTransactionID: "PSP-GHOST-001",
		MerchantReference: "GHOST-REF", Type: model.TxnTypeRefund,
		GrossAmount: d(50.00), NetAmount: d(50.00), Fee: d(0),
		Currency: "SGD", SettlementDate: t0,
	}}

	results := rec.Reconcile(txns, settlements)

	ghosts := filterByStatus(results, model.MatchStatusMissingInternal)
	if len(ghosts) != 1 {
		t.Fatalf("expected 1 ghost refund (missing_internal), got %d", len(ghosts))
	}
}

func TestOrphanedRecord(t *testing.T) {
	cfg := defaultCfg()
	rec := newReconciler(cfg)

	// Internal record with no PSP match
	txns := []model.Transaction{{
		ID: "TXN-ORPHAN", Type: model.TxnTypePayment, Amount: d(200.00),
		Currency: "SGD", Timestamp: t0, PSPReference: "ORPHAN-REF", PSPName: "PSP-C",
	}}
	settlements := []model.SettlementEntry{}

	results := rec.Reconcile(txns, settlements)

	orphans := filterByStatus(results, model.MatchStatusMissingPSP)
	if len(orphans) != 1 {
		t.Fatalf("expected 1 orphaned record (missing_psp), got %d", len(orphans))
	}
}

func TestDuplicateDetection(t *testing.T) {
	cfg := defaultCfg()
	rec := newReconciler(cfg)

	txns := []model.Transaction{{
		ID: "TXN-001", Type: model.TxnTypePayment, Amount: d(100.00),
		Currency: "SGD", Timestamp: t0, PSPReference: "REF-001", PSPName: "PSP-A",
	}}
	// Two settlement entries with same PSP transaction ID
	entry := model.SettlementEntry{
		PSPName: "PSP-A", PSPTransactionID: "PSP-DUP-001",
		MerchantReference: "REF-001", Type: model.TxnTypePayment,
		GrossAmount: d(100.00), NetAmount: d(97.00), Fee: d(3.00),
		Currency: "SGD", SettlementDate: t0.Add(1 * time.Hour),
	}
	settlements := []model.SettlementEntry{entry, entry}

	results := rec.Reconcile(txns, settlements)

	dupes := filterByStatus(results, model.MatchStatusDuplicate)
	if len(dupes) < 1 {
		t.Fatalf("expected at least 1 duplicate, got %d", len(dupes))
	}
}

func TestFuzzyMatching(t *testing.T) {
	cfg := defaultCfg()
	cfg.EnableFuzzyMatching = true
	rec := newReconciler(cfg)

	// Different references but same amount, currency, type, close timestamp
	txns := []model.Transaction{{
		ID: "TXN-FUZZY", Type: model.TxnTypePayment, Amount: d(250.00),
		Currency: "SGD", Timestamp: t0, PSPReference: "FUZZY-INT-REF", PSPName: "PSP-A",
	}}
	settlements := []model.SettlementEntry{{
		PSPName: "PSP-A", PSPTransactionID: "PSP-FUZZY-001",
		MerchantReference: "FUZZY-PSP-REF", Type: model.TxnTypePayment,
		GrossAmount: d(250.00), NetAmount: d(247.00), Fee: d(3.00),
		Currency: "SGD", SettlementDate: t0.Add(6 * time.Hour),
	}}

	results := rec.Reconcile(txns, settlements)

	matched := filterByStatus(results, model.MatchStatusMatched)
	if len(matched) != 1 {
		t.Fatalf("expected 1 fuzzy match, got %d matched", len(matched))
	}
	if matched[0].Confidence != model.ConfidenceLow {
		t.Errorf("expected low confidence for fuzzy match, got %q", matched[0].Confidence)
	}
}

func TestCrossCurrencyMatch(t *testing.T) {
	cfg := defaultCfg()
	rec := newReconciler(cfg)

	// Internal in SGD, PSP in MYR (rate: 1 MYR ≈ 0.23 USD, 1 SGD ≈ 0.75 USD)
	// So 100 SGD = 75 USD, need MYR amount that converts to ~100 SGD
	// 100 SGD * 0.75 / 0.23 ≈ 326.087 MYR
	myrAmount := d(100.00).Mul(decimal.NewFromFloat(0.75)).Div(decimal.NewFromFloat(0.23))

	txns := []model.Transaction{{
		ID: "TXN-CROSS", Type: model.TxnTypePayment, Amount: d(100.00),
		Currency: "SGD", Timestamp: t0, PSPReference: "CROSS-REF", PSPName: "PSP-B",
	}}
	settlements := []model.SettlementEntry{{
		PSPName: "PSP-B", PSPTransactionID: "PSP-CROSS-001",
		MerchantReference: "CROSS-REF", Type: model.TxnTypePayment,
		GrossAmount: myrAmount, NetAmount: myrAmount.Sub(d(5.00)), Fee: d(5.00),
		Currency: "MYR", SettlementDate: t0.Add(3 * time.Hour),
	}}

	results := rec.Reconcile(txns, settlements)

	matched := filterByStatus(results, model.MatchStatusMatched)
	if len(matched) != 1 {
		t.Fatalf("expected 1 cross-currency match, got %d", len(matched))
	}
	// Should have cross-currency note
	if matched[0].Notes == "" {
		t.Error("expected cross-currency conversion note on result")
	}
}

func TestCompareNetAmountFlag(t *testing.T) {
	cfg := defaultCfg()
	// Set PSP-B to compare net amount
	cfg.PSPMappings["PSP-B"] = config.PSPMapping{
		Name:             "PSP-B",
		CompareNetAmount: true,
	}
	rec := newReconciler(cfg)

	txns := []model.Transaction{{
		ID: "TXN-NET", Type: model.TxnTypePayment, Amount: d(97.00),
		Currency: "SGD", Timestamp: t0, PSPReference: "NET-REF", PSPName: "PSP-B",
	}}
	settlements := []model.SettlementEntry{{
		PSPName: "PSP-B", PSPTransactionID: "PSP-NET-001",
		MerchantReference: "NET-REF", Type: model.TxnTypePayment,
		GrossAmount: d(100.00), NetAmount: d(97.00), Fee: d(3.00),
		Currency: "SGD", SettlementDate: t0.Add(1 * time.Hour),
	}}

	results := rec.Reconcile(txns, settlements)

	matched := filterByStatus(results, model.MatchStatusMatched)
	if len(matched) != 1 {
		t.Fatalf("expected 1 match with net comparison, got %d", len(matched))
	}
	if !matched[0].AmountDiff.IsZero() {
		t.Errorf("expected zero diff when comparing net amount, got %s", matched[0].AmountDiff)
	}
}

func TestOverRefundDetection(t *testing.T) {
	cfg := defaultCfg()
	rec := newReconciler(cfg)

	txns := []model.Transaction{
		{
			ID: "PAY-001", Type: model.TxnTypePayment, Amount: d(100.00),
			Currency: "SGD", Timestamp: t0, PSPReference: "PAY-REF-001", PSPName: "PSP-A",
		},
		{
			ID: "REF-001", Type: model.TxnTypeRefund, Amount: d(60.00),
			Currency: "SGD", Timestamp: t0.Add(1 * time.Hour), PSPReference: "REF-PSP-001",
			PSPName: "PSP-A", OriginalPaymentID: "PAY-001",
		},
		{
			ID: "REF-002", Type: model.TxnTypeRefund, Amount: d(60.00),
			Currency: "SGD", Timestamp: t0.Add(2 * time.Hour), PSPReference: "REF-PSP-002",
			PSPName: "PSP-A", OriginalPaymentID: "PAY-001",
		},
	}

	settlements := []model.SettlementEntry{
		{
			PSPName: "PSP-A", PSPTransactionID: "PSP-PAY-001",
			MerchantReference: "PAY-REF-001", Type: model.TxnTypePayment,
			GrossAmount: d(100.00), NetAmount: d(97.00), Fee: d(3.00),
			Currency: "SGD", SettlementDate: t0.Add(1 * time.Hour),
		},
		{
			PSPName: "PSP-A", PSPTransactionID: "PSP-REF-001",
			MerchantReference: "REF-PSP-001", Type: model.TxnTypeRefund,
			GrossAmount: d(60.00), NetAmount: d(60.00), Fee: d(0),
			Currency: "SGD", SettlementDate: t0.Add(2 * time.Hour),
		},
		{
			PSPName: "PSP-A", PSPTransactionID: "PSP-REF-002",
			MerchantReference: "REF-PSP-002", Type: model.TxnTypeRefund,
			GrossAmount: d(60.00), NetAmount: d(60.00), Fee: d(0),
			Currency: "SGD", SettlementDate: t0.Add(3 * time.Hour),
		},
	}

	results := rec.Reconcile(txns, settlements)

	// Should have an over-refund discrepancy note
	found := false
	for _, r := range results {
		if r.MatchStatus == model.MatchStatusDiscrepancy && containsSubstring(r.Notes, "over-refund") {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected over-refund discrepancy but none found")
	}
}

// --- helpers ---

func filterByStatus(results []model.ReconciliationResult, status string) []model.ReconciliationResult {
	var out []model.ReconciliationResult
	for _, r := range results {
		if r.MatchStatus == status {
			out = append(out, r)
		}
	}
	return out
}

func containsSubstring(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(s) > 0 && contains(s, sub))
}

func contains(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
