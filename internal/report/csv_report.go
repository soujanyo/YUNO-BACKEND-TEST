package report

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/skytrade/reconciler/internal/model"
)

// WriteCSV writes the reconciliation results as a CSV file.
func WriteCSV(report *model.ReconciliationReport, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create CSV file: %w", err)
	}
	defer f.Close()
	return WriteCSVTo(report, f)
}

// WriteCSVTo writes CSV reconciliation results to any writer.
func WriteCSVTo(report *model.ReconciliationReport, w io.Writer) error {
	writer := csv.NewWriter(w)
	defer writer.Flush()

	// Header
	header := []string{
		"InternalID", "PSPName", "PSPTxnID", "MerchantRef",
		"Type", "InternalAmount", "InternalCurrency",
		"PSPGrossAmount", "PSPNetAmount", "PSPCurrency",
		"AmountDifference", "MatchStatus", "Confidence", "Notes",
		"RecommendedAction",
	}
	if err := writer.Write(header); err != nil {
		return err
	}

	for _, r := range report.Results {
		row := make([]string, len(header))

		if r.InternalTxn != nil {
			row[0] = r.InternalTxn.ID
			row[4] = r.InternalTxn.Type
			row[5] = r.InternalTxn.Amount.String()
			row[6] = r.InternalTxn.Currency
		}
		if r.PSPEntry != nil {
			row[1] = r.PSPEntry.PSPName
			row[2] = r.PSPEntry.PSPTransactionID
			row[3] = r.PSPEntry.MerchantReference
			if row[4] == "" {
				row[4] = r.PSPEntry.Type
			}
			row[7] = r.PSPEntry.GrossAmount.String()
			row[8] = r.PSPEntry.NetAmount.String()
			row[9] = r.PSPEntry.Currency
		}

		row[10] = r.AmountDiff.String()
		row[11] = r.MatchStatus
		row[12] = r.Confidence

		// Build notes from differences and notes field
		var notes []string
		for _, d := range r.Differences {
			notes = append(notes, fmt.Sprintf("%s: internal=%s vs psp=%s", d.Field, d.InternalValue, d.PSPValue))
		}
		if r.Notes != "" {
			notes = append(notes, r.Notes)
		}
		row[13] = strings.Join(notes, "; ")
		row[14] = r.RecommendedAction

		if err := writer.Write(row); err != nil {
			return err
		}
	}
	return nil
}
