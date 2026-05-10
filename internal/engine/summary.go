package engine

import (
	"github.com/shopspring/decimal"
	"github.com/skytrade/reconciler/internal/currency"
	"github.com/skytrade/reconciler/internal/model"
)

// CalculateSummary computes aggregate statistics from reconciliation results.
func CalculateSummary(results []model.ReconciliationResult, rates currency.RateProvider, normalizeCurrency string) model.Summary {
	summary := model.Summary{
		FinancialDiscrepancyByCurrency: make(map[string]decimal.Decimal),
	}

	pspStats := make(map[string]*model.PSPBreakdown)
	typeStats := make(map[string]*model.TypeBreakdown)

	for _, r := range results {
		summary.TotalProcessed++

		// Determine PSP name and type for breakdown
		pspName := "unknown"
		txnType := "unknown"
		if r.PSPEntry != nil {
			pspName = r.PSPEntry.PSPName
			txnType = r.PSPEntry.Type
		} else if r.InternalTxn != nil {
			pspName = r.InternalTxn.PSPName
			txnType = r.InternalTxn.Type
		}

		// Initialize breakdown entries if needed
		if _, ok := pspStats[pspName]; !ok {
			pspStats[pspName] = &model.PSPBreakdown{PSPName: pspName}
		}
		if _, ok := typeStats[txnType]; !ok {
			typeStats[txnType] = &model.TypeBreakdown{Type: txnType}
		}

		pspStats[pspName].TotalEntries++
		typeStats[txnType].TotalEntries++

		switch r.MatchStatus {
		case model.MatchStatusMatched:
			summary.MatchedCount++
			pspStats[pspName].Matched++
			typeStats[txnType].Matched++

		case model.MatchStatusDiscrepancy:
			summary.DiscrepancyCount++
			pspStats[pspName].Discrepancies++
			typeStats[txnType].Discrepancies++
			addDiscrepancy(&summary, r, rates, normalizeCurrency)

		case model.MatchStatusMissingInternal:
			summary.MissingInternalCount++
			pspStats[pspName].MissingInternal++
			typeStats[txnType].MissingInternal++
			addDiscrepancy(&summary, r, rates, normalizeCurrency)

		case model.MatchStatusMissingPSP:
			summary.MissingPSPCount++
			pspStats[pspName].MissingPSP++
			typeStats[txnType].MissingPSP++
			addDiscrepancy(&summary, r, rates, normalizeCurrency)

		case model.MatchStatusDuplicate:
			summary.DuplicateCount++
			pspStats[pspName].Duplicates++
			typeStats[txnType].Duplicates++
			addDiscrepancy(&summary, r, rates, normalizeCurrency)
		}
	}

	// Compute match percentage
	if summary.TotalProcessed > 0 {
		summary.MatchPercentage = float64(summary.MatchedCount) / float64(summary.TotalProcessed) * 100.0
	}

	// Convert maps to slices
	for _, v := range pspStats {
		summary.BreakdownByPSP = append(summary.BreakdownByPSP, *v)
	}
	for _, v := range typeStats {
		summary.BreakdownByType = append(summary.BreakdownByType, *v)
	}

	// Calculate total discrepancy in normalized currency
	totalUSD := decimal.Zero
	for curr, amount := range summary.FinancialDiscrepancyByCurrency {
		converted, err := rates.Convert(amount, curr, normalizeCurrency)
		if err == nil {
			totalUSD = totalUSD.Add(converted)
		} else {
			totalUSD = totalUSD.Add(amount) // fallback: assume same currency
		}
	}
	summary.TotalDiscrepancyUSD = totalUSD

	return summary
}

// addDiscrepancy adds the financial impact of a result to the summary's currency breakdown.
func addDiscrepancy(summary *model.Summary, r model.ReconciliationResult, rates currency.RateProvider, normCurrency string) {
	var amount decimal.Decimal
	var curr string

	switch {
	case r.MatchStatus == model.MatchStatusDiscrepancy:
		// Use the amount difference
		amount = r.AmountDiff
		if r.InternalTxn != nil {
			curr = r.InternalTxn.Currency
		} else if r.PSPEntry != nil {
			curr = r.PSPEntry.Currency
		}
	case r.MatchStatus == model.MatchStatusMissingInternal && r.PSPEntry != nil:
		// Ghost refund: full PSP amount is the discrepancy
		amount = r.PSPEntry.GrossAmount
		curr = r.PSPEntry.Currency
	case r.MatchStatus == model.MatchStatusMissingPSP && r.InternalTxn != nil:
		// Orphaned: full internal amount is the discrepancy
		amount = r.InternalTxn.Amount
		curr = r.InternalTxn.Currency
	case r.MatchStatus == model.MatchStatusDuplicate:
		if r.PSPEntry != nil {
			amount = r.PSPEntry.GrossAmount
			curr = r.PSPEntry.Currency
		} else if r.InternalTxn != nil {
			amount = r.InternalTxn.Amount
			curr = r.InternalTxn.Currency
		}
	}

	if curr == "" || amount.IsZero() {
		return
	}

	existing := summary.FinancialDiscrepancyByCurrency[curr]
	summary.FinancialDiscrepancyByCurrency[curr] = existing.Add(amount)
}
