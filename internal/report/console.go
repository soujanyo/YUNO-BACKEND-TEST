package report

import (
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	"github.com/skytrade/reconciler/internal/model"
)

// PrintConsoleSummary prints a human-readable summary table to stdout.
func PrintConsoleSummary(report *model.ReconciliationReport, w io.Writer) {
	if w == nil {
		w = os.Stdout
	}

	fmt.Fprintf(w, "\n╔══════════════════════════════════════════════════════════════╗\n")
	fmt.Fprintf(w, "║           RECONCILIATION REPORT — Run #%-5d                ║\n", report.RunID)
	fmt.Fprintf(w, "║           %s                         ║\n", report.CreatedAt.Format("2006-01-02 15:04:05 UTC"))
	fmt.Fprintf(w, "╠══════════════════════════════════════════════════════════════╣\n")

	s := report.Summary
	fmt.Fprintf(w, "║  Total Transactions Processed:  %-28d ║\n", s.TotalProcessed)
	fmt.Fprintf(w, "║  ✅ Perfect Matches:             %-4d (%.1f%%)                    ║\n", s.MatchedCount, s.MatchPercentage)
	fmt.Fprintf(w, "║  ⚠️  Discrepancies:               %-28d ║\n", s.DiscrepancyCount)
	fmt.Fprintf(w, "║  🚨 Missing from Internal:       %-28d ║\n", s.MissingInternalCount)
	fmt.Fprintf(w, "║  🚨 Missing from PSP:            %-28d ║\n", s.MissingPSPCount)
	fmt.Fprintf(w, "║  ⚠️  Duplicates:                  %-28d ║\n", s.DuplicateCount)
	fmt.Fprintf(w, "║                                                              ║\n")
	fmt.Fprintf(w, "║  Total Financial Discrepancy:    $%-27s ║\n", s.TotalDiscrepancyUSD.StringFixed(2)+" USD")
	fmt.Fprintf(w, "╠══════════════════════════════════════════════════════════════╣\n")

	// Discrepancy by currency
	if len(s.FinancialDiscrepancyByCurrency) > 0 {
		fmt.Fprintf(w, "║  Discrepancy by Currency:                                    ║\n")
		for curr, amount := range s.FinancialDiscrepancyByCurrency {
			fmt.Fprintf(w, "║    %-4s: %-51s ║\n", curr, amount.StringFixed(2))
		}
		fmt.Fprintf(w, "╠══════════════════════════════════════════════════════════════╣\n")
	}

	// Breakdown by PSP
	fmt.Fprintf(w, "║  Breakdown by PSP:                                           ║\n")
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "║    PSP\tMatched\tDiscrep\tGhosts\tOrphans\tDupes\t       ║\n")
	for _, b := range s.BreakdownByPSP {
		fmt.Fprintf(tw, "║    %s\t%d\t%d\t%d\t%d\t%d\t       ║\n",
			b.PSPName, b.Matched, b.Discrepancies, b.MissingInternal, b.MissingPSP, b.Duplicates)
	}
	tw.Flush()

	fmt.Fprintf(w, "╠══════════════════════════════════════════════════════════════╣\n")

	// Breakdown by type
	fmt.Fprintf(w, "║  Breakdown by Type:                                          ║\n")
	tw2 := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw2, "║    Type\tMatched\tDiscrep\tGhosts\tOrphans\tDupes\t       ║\n")
	for _, b := range s.BreakdownByType {
		fmt.Fprintf(tw2, "║    %s\t%d\t%d\t%d\t%d\t%d\t       ║\n",
			b.Type, b.Matched, b.Discrepancies, b.MissingInternal, b.MissingPSP, b.Duplicates)
	}
	tw2.Flush()

	fmt.Fprintf(w, "╚══════════════════════════════════════════════════════════════╝\n\n")

	// Print details of discrepancies and issues
	printIssueDetails(report, w)
}

func printIssueDetails(report *model.ReconciliationReport, w io.Writer) {
	issues := 0
	for _, r := range report.Results {
		if r.MatchStatus != model.MatchStatusMatched {
			issues++
		}
	}
	if issues == 0 {
		fmt.Fprintf(w, "No issues found — all transactions reconciled perfectly.\n")
		return
	}

	fmt.Fprintf(w, "━━━ ISSUES REQUIRING INVESTIGATION (%d) ━━━\n\n", issues)

	for i, r := range report.Results {
		if r.MatchStatus == model.MatchStatusMatched {
			continue
		}

		fmt.Fprintf(w, "  [%d] %s", i+1, statusLabel(r.MatchStatus))
		if r.Confidence == model.ConfidenceLow {
			fmt.Fprintf(w, " (low confidence)")
		}
		fmt.Fprintf(w, "\n")

		if r.InternalTxn != nil {
			fmt.Fprintf(w, "      Internal: ID=%s, Type=%s, Amount=%s %s, Ref=%s\n",
				r.InternalTxn.ID, r.InternalTxn.Type, r.InternalTxn.Amount.String(), r.InternalTxn.Currency, r.InternalTxn.PSPReference)
		}
		if r.PSPEntry != nil {
			fmt.Fprintf(w, "      PSP:      %s, TxnID=%s, MerchRef=%s, Gross=%s %s, Net=%s\n",
				r.PSPEntry.PSPName, r.PSPEntry.PSPTransactionID, r.PSPEntry.MerchantReference,
				r.PSPEntry.GrossAmount.String(), r.PSPEntry.Currency, r.PSPEntry.NetAmount.String())
		}
		if len(r.Differences) > 0 {
			for _, d := range r.Differences {
				fmt.Fprintf(w, "      Diff:     %s — internal=%q vs psp=%q  %s\n", d.Field, d.InternalValue, d.PSPValue, d.Notes)
			}
		}
		if r.Notes != "" {
			fmt.Fprintf(w, "      Note:     %s\n", r.Notes)
		}
		if r.RecommendedAction != "" {
			fmt.Fprintf(w, "      Action:   %s\n", r.RecommendedAction)
		}
		fmt.Fprintf(w, "\n")
	}
}

func statusLabel(status string) string {
	switch status {
	case model.MatchStatusDiscrepancy:
		return "⚠️  DISCREPANCY"
	case model.MatchStatusMissingInternal:
		return "🚨 GHOST REFUND (missing from internal)"
	case model.MatchStatusMissingPSP:
		return "🚨 ORPHANED (missing from PSP)"
	case model.MatchStatusDuplicate:
		return "⚠️  DUPLICATE"
	default:
		return status
	}
}
