package engine

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"github.com/skytrade/reconciler/internal/config"
	"github.com/skytrade/reconciler/internal/currency"
	"github.com/skytrade/reconciler/internal/model"
)

// fuzzyCandidate represents a potential fuzzy match with a quality score.
type fuzzyCandidate struct {
	si    int
	ti    int
	score float64 // lower is better
}

// Reconciler performs multi-source reconciliation using a 5-pass algorithm.
type Reconciler struct {
	cfg   *config.MatchingConfig
	rates currency.RateProvider
}

// NewReconciler creates a reconciler with given config and rate provider.
func NewReconciler(cfg *config.MatchingConfig, rates currency.RateProvider) *Reconciler {
	return &Reconciler{cfg: cfg, rates: rates}
}

// Reconcile runs the full reconciliation algorithm and returns results.
func (r *Reconciler) Reconcile(transactions []model.Transaction, settlements []model.SettlementEntry) []model.ReconciliationResult {
	var results []model.ReconciliationResult

	// Track which entries have been matched
	matchedTxns := make(map[int]bool)        // index in transactions
	matchedSettlements := make(map[int]bool)  // index in settlements

	// --- Pass 1: Build lookup indexes ---
	// Index transactions by PSP reference (case-insensitive, trimmed)
	txnByRef := make(map[string][]int) // normalized ref → []index
	for i, txn := range transactions {
		key := normalizeRef(txn.PSPReference)
		if key != "" {
			txnByRef[key] = append(txnByRef[key], i)
		}
	}

	// Index settlements by merchant reference
	settlByRef := make(map[string][]int)
	for i, entry := range settlements {
		key := normalizeRef(entry.MerchantReference)
		if key != "" {
			settlByRef[key] = append(settlByRef[key], i)
		}
	}

	// Index settlements by PSP transaction ID (for bi-directional lookup)
	settlByPSPTxnID := make(map[string][]int)
	for i, entry := range settlements {
		key := normalizeRef(entry.PSPTransactionID)
		if key != "" {
			settlByPSPTxnID[key] = append(settlByPSPTxnID[key], i)
		}
	}

	// --- Pass 2 & 3: Match by identifier and classify ---
	// Forward: settlement merchant_reference → internal psp_reference
	for si, entry := range settlements {
		ref := normalizeRef(entry.MerchantReference)
		if ref == "" {
			continue
		}

		txnIndices, found := txnByRef[ref]
		if !found || len(txnIndices) == 0 {
			continue
		}

		for _, ti := range txnIndices {
			if matchedTxns[ti] {
				continue
			}
			result := r.classifyMatch(&transactions[ti], &entry)
			result.Confidence = model.ConfidenceHigh
			results = append(results, result)
			matchedTxns[ti] = true
			matchedSettlements[si] = true
			break
		}
	}

	// Reverse: internal psp_reference → settlement PSP transaction ID
	// Catches cases where PSP omits merchant references but internal system
	// recorded the PSP's transaction ID.
	for ti, txn := range transactions {
		if matchedTxns[ti] {
			continue
		}
		ref := normalizeRef(txn.PSPReference)
		if ref == "" {
			continue
		}

		settlIndices, found := settlByPSPTxnID[ref]
		if !found || len(settlIndices) == 0 {
			continue
		}

		for _, si := range settlIndices {
			if matchedSettlements[si] {
				continue
			}
			entry := settlements[si]
			result := r.classifyMatch(&transactions[ti], &entry)
			result.Confidence = model.ConfidenceHigh
			if result.Notes == "" {
				result.Notes = "matched via reverse lookup (internal psp_reference → PSP transaction ID)"
			}
			results = append(results, result)
			matchedTxns[ti] = true
			matchedSettlements[si] = true
			break
		}
	}

	// --- Pass 4: Identify unmatched ---
	unmatchedTxns := make([]int, 0)
	for i := range transactions {
		if !matchedTxns[i] {
			unmatchedTxns = append(unmatchedTxns, i)
		}
	}

	unmatchedSettlements := make([]int, 0)
	for i := range settlements {
		if !matchedSettlements[i] {
			unmatchedSettlements = append(unmatchedSettlements, i)
		}
	}

	// --- Pass 4b: Fallback fuzzy matching ---
	if r.cfg.EnableFuzzyMatching {
		// Scored fuzzy matching: for each unmatched settlement, score ALL candidate
		// internal transactions and pick the best one (lowest combined score).
		var candidates []fuzzyCandidate

		for _, si := range unmatchedSettlements {
			entry := &settlements[si]
			bestScore := -1.0
			bestTI := -1

			for _, ti := range unmatchedTxns {
				txn := &transactions[ti]
				score, ok := r.fuzzyScore(txn, entry)
				if !ok {
					continue
				}
				if bestTI == -1 || score < bestScore {
					bestScore = score
					bestTI = ti
				}
			}

			if bestTI >= 0 {
				candidates = append(candidates, fuzzyCandidate{si: si, ti: bestTI, score: bestScore})
			}
		}

		// Sort by score (best first) and greedily assign, preventing double-assignment
		sortCandidates(candidates)
		fuzzyMatchedTxns := make(map[int]bool)
		fuzzyMatchedSettlements := make(map[int]bool)

		for _, c := range candidates {
			if fuzzyMatchedTxns[c.ti] || fuzzyMatchedSettlements[c.si] {
				continue
			}
			result := r.classifyMatch(&transactions[c.ti], &settlements[c.si])
			result.Confidence = model.ConfidenceLow
			result.Notes = fmt.Sprintf("matched via fuzzy matching (score=%.4f, amount+currency+timestamp+type)", c.score)
			results = append(results, result)
			fuzzyMatchedTxns[c.ti] = true
			fuzzyMatchedSettlements[c.si] = true
			matchedTxns[c.ti] = true
			matchedSettlements[c.si] = true
		}

		// Update unmatched lists
		unmatchedTxns = unmatchedTxns[:0]
		for i := range transactions {
			if !matchedTxns[i] {
				unmatchedTxns = append(unmatchedTxns, i)
			}
		}
		unmatchedSettlements = unmatchedSettlements[:0]
		for i := range settlements {
			if !matchedSettlements[i] {
				unmatchedSettlements = append(unmatchedSettlements, i)
			}
		}
	}

	// --- Pass 4c: Split settlement aggregation ---
	// Group remaining unmatched settlements by merchant reference. If multiple
	// entries share the same ref, sum their amounts and try matching the total
	// against an unmatched internal transaction (handles partial captures).
	splitGroups := make(map[string][]int) // merchantRef → []settlement indices
	for _, si := range unmatchedSettlements {
		ref := normalizeRef(settlements[si].MerchantReference)
		if ref != "" {
			splitGroups[ref] = append(splitGroups[ref], si)
		}
	}
	for ref, siGroup := range splitGroups {
		if len(siGroup) < 2 {
			continue
		}
		totalGross := decimal.Zero
		for _, si := range siGroup {
			totalGross = totalGross.Add(settlements[si].GrossAmount)
		}
		txnIndices, found := txnByRef[ref]
		if !found {
			continue
		}
		for _, ti := range txnIndices {
			if matchedTxns[ti] {
				continue
			}
			amountDiff := transactions[ti].Amount.Sub(totalGross).Abs()
			absThreshold := decimal.NewFromFloat(r.cfg.AmountThresholdAbsolute)
			if amountDiff.LessThanOrEqual(absThreshold) {
				for _, si := range siGroup {
					entry := settlements[si]
					results = append(results, model.ReconciliationResult{
						MatchStatus: model.MatchStatusMatched,
						Confidence:  model.ConfidenceHigh,
						InternalTxn: &transactions[ti],
						PSPEntry:    &entry,
						Notes:       fmt.Sprintf("split settlement: %d PSP entries summing to %s matched internal amount %s", len(siGroup), totalGross.String(), transactions[ti].Amount.String()),
					})
					matchedSettlements[si] = true
				}
				matchedTxns[ti] = true
				break
			}
		}
	}

	// Rebuild unmatched lists after split-settlement matching
	unmatchedTxns = unmatchedTxns[:0]
	for i := range transactions {
		if !matchedTxns[i] {
			unmatchedTxns = append(unmatchedTxns, i)
		}
	}
	unmatchedSettlements = unmatchedSettlements[:0]
	for i := range settlements {
		if !matchedSettlements[i] {
			unmatchedSettlements = append(unmatchedSettlements, i)
		}
	}

	// Remaining unmatched settlements → missing_internal (ghost refunds)
	for _, si := range unmatchedSettlements {
		entry := settlements[si]
		results = append(results, model.ReconciliationResult{
			MatchStatus:       model.MatchStatusMissingInternal,
			PSPEntry:          &entry,
			Notes:             "ghost: PSP record with no matching internal transaction",
			RecommendedAction: "Verify with PSP or raise chargeback if fraudulent",
		})
	}

	// Remaining unmatched transactions → missing_psp (orphaned)
	for _, ti := range unmatchedTxns {
		txn := transactions[ti]
		results = append(results, model.ReconciliationResult{
			MatchStatus:       model.MatchStatusMissingPSP,
			InternalTxn:       &txn,
			Notes:             "orphaned: internal record with no matching PSP settlement",
			RecommendedAction: "Check PSP portal for settlement status; may be pending or failed",
		})
	}

	// --- Pass 5: Detect duplicates ---
	results = r.detectDuplicates(results, transactions, settlements)

	// --- Pass 6: Cumulative refund validation ---
	results = r.validateRefunds(results, transactions)

	return results
}

// classifyMatch compares a matched pair and determines if it's a perfect match or discrepancy.
func (r *Reconciler) classifyMatch(txn *model.Transaction, entry *model.SettlementEntry) model.ReconciliationResult {
	result := model.ReconciliationResult{
		MatchStatus: model.MatchStatusMatched,
		InternalTxn: txn,
		PSPEntry:    entry,
	}

	var diffs []model.Difference

	// Determine which PSP amount to compare
	pspAmount := entry.GrossAmount
	pspMapping, hasPSPMapping := r.cfg.PSPMappings[entry.PSPName]
	if hasPSPMapping && pspMapping.CompareNetAmount {
		pspAmount = entry.NetAmount
	}

	// Compare amounts (with currency conversion if needed)
	internalAmount := txn.Amount
	compareAmount := pspAmount

	if txn.Currency != entry.Currency {
		// Convert PSP amount to internal currency for comparison
		converted, err := r.rates.Convert(pspAmount, entry.Currency, txn.Currency)
		if err == nil {
			compareAmount = converted
		}
	}

	amountDiff := internalAmount.Sub(compareAmount).Abs()
	result.AmountDiff = amountDiff

	// Note cross-currency conversion on the result
	if txn.Currency != entry.Currency {
		result.Notes = fmt.Sprintf("cross-currency: internal %s %s vs PSP %s %s (converted to %s for comparison)",
			internalAmount.String(), txn.Currency, pspAmount.String(), entry.Currency, txn.Currency)
	}

	// Check if amount difference exceeds thresholds
	absThreshold := decimal.NewFromFloat(r.cfg.AmountThresholdAbsolute)
	pctThreshold := decimal.NewFromFloat(r.cfg.AmountThresholdPercent / 100.0)
	pctDiff := decimal.Zero
	if !internalAmount.IsZero() {
		pctDiff = amountDiff.Div(internalAmount)
	}

	if amountDiff.GreaterThan(absThreshold) && pctDiff.GreaterThan(pctThreshold) {
		diffs = append(diffs, model.Difference{
			Field:         "amount",
			InternalValue: internalAmount.String(),
			PSPValue:      pspAmount.String(),
			Notes:         "difference: " + amountDiff.String() + " (" + pctDiff.Mul(decimal.NewFromInt(100)).StringFixed(2) + "%)",
		})
	}

	// Compare types
	if txn.Type != entry.Type {
		diffs = append(diffs, model.Difference{
			Field:         "type",
			InternalValue: txn.Type,
			PSPValue:      entry.Type,
		})
	}

	// Compare timestamps (only flag if beyond tolerance AND there are other issues)
	timeDiff := absDuration(txn.Timestamp.Sub(entry.SettlementDate))
	toleranceDuration := time.Duration(r.cfg.TimestampToleranceHours) * time.Hour
	if timeDiff > toleranceDuration {
		diffs = append(diffs, model.Difference{
			Field:         "timestamp",
			InternalValue: txn.Timestamp.Format(time.RFC3339),
			PSPValue:      entry.SettlementDate.Format(time.RFC3339),
			Notes:         "difference exceeds tolerance of " + toleranceDuration.String(),
		})
	}

	if len(diffs) > 0 {
		result.MatchStatus = model.MatchStatusDiscrepancy
		result.Differences = diffs
		result.RecommendedAction = r.suggestAction(result)
	}

	return result
}

// fuzzyScore returns a match score for a transaction/settlement pair.
// Lower score = better match. Returns (score, true) if the pair is a viable candidate,
// or (0, false) if they cannot match at all.
// Score = normalized_amount_diff (0-1) * 0.6 + normalized_time_diff (0-1) * 0.4
func (r *Reconciler) fuzzyScore(txn *model.Transaction, entry *model.SettlementEntry) (float64, bool) {
	// Type must match
	if txn.Type != entry.Type {
		return 0, false
	}

	// Compare amounts (with currency conversion)
	pspAmount := entry.GrossAmount
	pspMapping, hasPSPMapping := r.cfg.PSPMappings[entry.PSPName]
	if hasPSPMapping && pspMapping.CompareNetAmount {
		pspAmount = entry.NetAmount
	}

	compareAmount := pspAmount
	if txn.Currency != entry.Currency {
		converted, err := r.rates.Convert(pspAmount, entry.Currency, txn.Currency)
		if err != nil {
			return 0, false
		}
		compareAmount = converted
	}

	// Amount must be within threshold
	amountDiff := txn.Amount.Sub(compareAmount).Abs()
	absThreshold := decimal.NewFromFloat(r.cfg.AmountThresholdAbsolute)
	if amountDiff.GreaterThan(absThreshold) {
		return 0, false
	}

	// Timestamp must be within tolerance
	timeDiff := absDuration(txn.Timestamp.Sub(entry.SettlementDate))
	tolerance := time.Duration(r.cfg.TimestampToleranceHours) * time.Hour
	if timeDiff > tolerance {
		return 0, false
	}

	// Compute score: weighted combination of amount closeness and time closeness
	amountScore := 0.0
	if !txn.Amount.IsZero() {
		amountScore = amountDiff.Div(txn.Amount).InexactFloat64()
	}
	timeScore := float64(timeDiff) / float64(tolerance)

	return amountScore*0.6 + timeScore*0.4, true
}

// sortCandidates sorts fuzzy match candidates by score ascending (best first).
func sortCandidates(candidates []fuzzyCandidate) {
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].score < candidates[j].score
	})
}

// detectDuplicates scans for duplicate entries in either system and adds duplicate results.
func (r *Reconciler) detectDuplicates(results []model.ReconciliationResult, transactions []model.Transaction, settlements []model.SettlementEntry) []model.ReconciliationResult {
	// Check for duplicate PSP transaction IDs in settlements
	pspIDCount := make(map[string][]int) // psp_txn_id → indices
	for i, entry := range settlements {
		key := entry.PSPName + ":" + entry.PSPTransactionID
		pspIDCount[key] = append(pspIDCount[key], i)
	}

	for _, indices := range pspIDCount {
		if len(indices) <= 1 {
			continue
		}
		// Found duplicates in settlement
		for _, idx := range indices[1:] { // skip the first one (it's the "original")
			entry := settlements[idx]
			results = append(results, model.ReconciliationResult{
				MatchStatus:       model.MatchStatusDuplicate,
				PSPEntry:          &entry,
				Notes:             "duplicate PSP transaction ID in settlement report",
				RecommendedAction: "Verify with PSP if this is a genuine duplicate charge requiring reversal",
			})
		}
	}

	// Check for duplicate internal references pointing to same refund
	txnRefCount := make(map[string][]int)
	for i, txn := range transactions {
		if txn.Type == model.TxnTypeRefund && txn.PSPReference != "" {
			key := txn.PSPReference + ":" + txn.Amount.String()
			txnRefCount[key] = append(txnRefCount[key], i)
		}
	}

	for _, indices := range txnRefCount {
		if len(indices) <= 1 {
			continue
		}
		for _, idx := range indices[1:] {
			txn := transactions[idx]
			results = append(results, model.ReconciliationResult{
				MatchStatus:       model.MatchStatusDuplicate,
				InternalTxn:       &txn,
				Notes:             "duplicate refund in internal ledger (same reference + amount)",
				RecommendedAction: "Check if duplicate refund was intentional; reverse if accidental",
			})
		}
	}

	return results
}

// normalizeRef standardizes reference strings for comparison.
func normalizeRef(ref string) string {
	return strings.ToLower(strings.TrimSpace(ref))
}

// suggestAction returns an actionable remediation suggestion based on the discrepancy type.
func (r *Reconciler) suggestAction(result model.ReconciliationResult) string {
	for _, d := range result.Differences {
		switch d.Field {
		case "amount":
			if result.AmountDiff.GreaterThan(decimal.NewFromInt(100)) {
				return "High-value amount mismatch — escalate to finance team and request PSP transaction detail"
			}
			return "Compare fee structure with PSP; reconcile manually if within acceptable variance"
		case "type":
			return "Critical: transaction type mismatch — investigate for potential fraud or processing error"
		case "timestamp":
			return "Settlement timing anomaly — verify with PSP if processing delay is expected"
		}
	}
	return ""
}

// absDuration returns the absolute value of a duration.
func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// validateRefunds groups refunds by their OriginalPaymentID and flags
// cases where cumulative refunds exceed the original payment amount.
func (r *Reconciler) validateRefunds(results []model.ReconciliationResult, transactions []model.Transaction) []model.ReconciliationResult {
	// Build a map of payment ID → payment amount
	paymentAmounts := make(map[string]decimal.Decimal)
	for _, txn := range transactions {
		if txn.Type == model.TxnTypePayment {
			paymentAmounts[txn.ID] = txn.Amount
		}
	}

	// Sum refunds by original payment ID
	refundTotals := make(map[string]decimal.Decimal) // originalPaymentID → total refunded
	for _, txn := range transactions {
		if txn.Type == model.TxnTypeRefund && txn.OriginalPaymentID != "" {
			refundTotals[txn.OriginalPaymentID] = refundTotals[txn.OriginalPaymentID].Add(txn.Amount)
		}
	}

	// Flag over-refunded payments
	flagged := make(map[string]bool)
	for paymentID, totalRefund := range refundTotals {
		originalAmount, exists := paymentAmounts[paymentID]
		if !exists {
			continue
		}
		if totalRefund.GreaterThan(originalAmount) {
			flagged[paymentID] = true
			results = append(results, model.ReconciliationResult{
				MatchStatus: model.MatchStatusDiscrepancy,
				Notes: fmt.Sprintf("over-refund: total refunds %s exceed original payment %s for payment %s",
					totalRefund.StringFixed(2), originalAmount.StringFixed(2), paymentID),
				RecommendedAction: "Investigate over-refund; may indicate duplicate refund processing or fraud",
			})
		}
	}

	return results
}
