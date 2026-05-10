package main

import (
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"time"
)

// This script generates realistic test data for the reconciliation engine.
// It creates an internal ledger and three PSP settlement reports with
// deliberately planted mismatches for testing.

type ledgerEntry struct {
	ID                string `json:"internal_id"`
	Type              string `json:"type"`
	Amount            string `json:"amount"`
	Currency          string `json:"currency"`
	Timestamp         string `json:"timestamp"`
	CustomerID        string `json:"customer_id"`
	PSPReference      string `json:"psp_reference"`
	OriginalPaymentID string `json:"original_payment_id,omitempty"`
	Status            string `json:"status"`
	PSPName           string `json:"psp_name"`
}

type xmlTransaction struct {
	XMLName        xml.Name `xml:"Transaction"`
	TransactionRef string   `xml:"TransactionRef"`
	MerchRef       string   `xml:"MerchRef"`
	Amount         string   `xml:"Amount"`
	ServiceFee     string   `xml:"ServiceFee"`
	SettledAmount  string   `xml:"SettledAmount"`
	TransType      string   `xml:"TransType"`
	TransStatus    string   `xml:"TransStatus"`
	SettleDate     string   `xml:"SettleDate"`
	Curr           string   `xml:"Curr"`
}

func main() {
	rng := rand.New(rand.NewSource(42)) // fixed seed for reproducibility
	outputDir := "internal/testdata"
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		panic(err)
	}

	// Base date for the 7-day range
	baseDate := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)

	currencies := []string{"SGD", "MYR", "IDR", "USD"}
	currencyWeights := []float64{0.4, 0.3, 0.2, 0.1}
	// Typical transaction amounts per currency
	amountRanges := map[string][2]float64{
		"SGD": {20, 500},
		"MYR": {50, 2000},
		"IDR": {100000, 5000000},
		"USD": {10, 300},
	}

	// --- Generate internal ledger ---
	var ledger []ledgerEntry
	var pspAEntries [][]string // CSV rows
	var pspBEntries []map[string]interface{}
	var pspCEntries []xmlTransaction

	// Counters for PSP assignment
	pspACount, pspBCount, pspCCount := 0, 0, 0
	customerIDs := generateCustomerIDs(rng, 30)

	// Track which entries we'll use for planted mismatches
	// We'll generate 100 normal transactions then modify some for mismatch scenarios
	type txnPair struct {
		ledgerIdx int
		pspRef    string
		pspName   string
		amount    string
		currency  string
		txnType   string
		timestamp time.Time
	}
	var pairs []txnPair

	txnCounter := 0
	for i := 0; i < 70; i++ { // 70 payments
		txnCounter++
		currency := pickCurrency(rng, currencies, currencyWeights)
		amount := randomAmount(rng, amountRanges[currency])
		ts := baseDate.Add(time.Duration(rng.Intn(7*24)) * time.Hour).Add(time.Duration(rng.Intn(60)) * time.Minute)
		customerID := customerIDs[rng.Intn(len(customerIDs))]
		pspName := assignPSP(rng, &pspACount, &pspBCount, &pspCCount)
		internalID := fmt.Sprintf("ORD-%05d", txnCounter)
		pspRef := fmt.Sprintf("REF-%s-%05d", pspName, txnCounter)

		ledger = append(ledger, ledgerEntry{
			ID:         internalID,
			Type:       "payment",
			Amount:     amount,
			Currency:   currency,
			Timestamp:  ts.Format("2006-01-02T15:04:05Z"),
			CustomerID: customerID,
			PSPReference: pspRef,
			Status:     "settled",
			PSPName:    pspName,
		})

		pairs = append(pairs, txnPair{
			ledgerIdx: len(ledger) - 1,
			pspRef:    pspRef,
			pspName:   pspName,
			amount:    amount,
			currency:  currency,
			txnType:   "payment",
			timestamp: ts,
		})
	}

	// 30 refunds (some linked to payments above)
	for i := 0; i < 30; i++ {
		txnCounter++
		// Pick a random payment to refund
		paymentIdx := rng.Intn(len(pairs))
		payment := pairs[paymentIdx]

		// Refund amount: full or partial
		refundAmount := payment.amount
		if rng.Float64() < 0.3 { // 30% are partial refunds
			origAmt := parseFloat(payment.amount)
			refundAmount = fmt.Sprintf("%.2f", origAmt*float64(rng.Intn(70)+20)/100.0)
		}

		ts := payment.timestamp.Add(time.Duration(rng.Intn(48)+1) * time.Hour)
		internalID := fmt.Sprintf("RFD-%05d", txnCounter)
		pspRef := fmt.Sprintf("REF-%s-%05d", payment.pspName, txnCounter)

		ledger = append(ledger, ledgerEntry{
			ID:                internalID,
			Type:              "refund",
			Amount:            refundAmount,
			Currency:          payment.currency,
			Timestamp:         ts.Format("2006-01-02T15:04:05Z"),
			CustomerID:        customerIDs[rng.Intn(len(customerIDs))],
			PSPReference:      pspRef,
			OriginalPaymentID: payment.pspRef,
			Status:            "settled",
			PSPName:           payment.pspName,
		})

		pairs = append(pairs, txnPair{
			ledgerIdx: len(ledger) - 1,
			pspRef:    pspRef,
			pspName:   payment.pspName,
			amount:    refundAmount,
			currency:  payment.currency,
			txnType:   "refund",
			timestamp: ts,
		})
	}

	// --- Now generate PSP settlement entries for MATCHING transactions ---
	// Skip some entries to create orphaned internal records (indices 95, 98)
	// Modify some amounts to create discrepancies (indices 72, 80, 85)
	// We'll add ghost refunds at the end (PSP entries with no internal match)
	// We'll duplicate entries at indices 75, 76

	orphanedIndices := map[int]bool{95: true, 98: true}
	discrepancyIndices := map[int]bool{72: true, 80: true, 85: true}
	duplicateIndices := map[int]bool{75: true, 76: true}

	for i, pair := range pairs {
		if orphanedIndices[i] {
			continue // Don't create PSP entry → orphaned internal record
		}

		feeRate := 0.015 + rng.Float64()*0.015 // 1.5-3% fee
		amount := parseFloat(pair.amount)
		fee := amount * feeRate
		netAmount := amount - fee

		// Apply amount discrepancy for specific indices
		pspGrossAmount := pair.amount
		if discrepancyIndices[i] {
			// Modify PSP amount significantly (simulating fee confusion or partial processing)
			// Use large enough values to exceed both absolute ($0.50) and percentage (1%) thresholds
			discrepancyAmounts := []float64{-15.00, -25.50, 50.00}
			discIdx := 0
			for idx := range discrepancyIndices {
				if idx == i {
					break
				}
				discIdx++
			}
			if discIdx < len(discrepancyAmounts) {
				newAmount := amount + discrepancyAmounts[discIdx%len(discrepancyAmounts)]
				pspGrossAmount = fmt.Sprintf("%.2f", newAmount)
				fee = newAmount * feeRate
				netAmount = newAmount - fee
			}
		}

		// Settlement date is 1-2 days after transaction
		settlDate := pair.timestamp.Add(time.Duration(24+rng.Intn(24)) * time.Hour)

		switch pair.pspName {
		case "PSP-A":
			row := []string{
				fmt.Sprintf("PSPA_TXN_%06d", i+1000),
				pair.pspRef,
				pspGrossAmount,
				fmt.Sprintf("%.2f", fee),
				fmt.Sprintf("%.2f", netAmount),
				pair.txnType,
				"settled",
				settlDate.Format("2006-01-02T15:04:05Z"),
				pair.currency,
			}
			pspAEntries = append(pspAEntries, row)

			// Add duplicate for specific indices
			if duplicateIndices[i] {
				dupRow := make([]string, len(row))
				copy(dupRow, row)
				pspAEntries = append(pspAEntries, dupRow)
			}

		case "PSP-B":
			entry := map[string]interface{}{
				"transaction_id": fmt.Sprintf("PSPB-%06d", i+2000),
				"external_id":    pair.pspRef,
				"total_amount":   pspGrossAmount,
				"processing_fee": fmt.Sprintf("%.2f", fee),
				"payout_amount":  fmt.Sprintf("%.2f", netAmount),
				"txn_type":       pair.txnType,
				"state":          "completed",
				"processed_date": settlDate.Format("2006-01-02 15:04:05"),
				"ccy":            pair.currency,
			}
			pspBEntries = append(pspBEntries, entry)

		case "PSP-C":
			entry := xmlTransaction{
				TransactionRef: fmt.Sprintf("PSPC/%06d", i+3000),
				MerchRef:       pair.pspRef,
				Amount:         pspGrossAmount,
				ServiceFee:     fmt.Sprintf("%.2f", fee),
				SettledAmount:  fmt.Sprintf("%.2f", netAmount),
				TransType:      pair.txnType,
				TransStatus:    "processed",
				SettleDate:     settlDate.Format("02/01/2006 15:04:05"),
				Curr:           pair.currency,
			}
			pspCEntries = append(pspCEntries, entry)
		}
	}

	// --- Add 4 ghost refunds (PSP entries with NO internal match) ---
	ghostRefunds := []struct {
		psp      string
		amount   string
		currency string
	}{
		{"PSP-A", "89.99", "SGD"},
		{"PSP-A", "245.50", "MYR"},
		{"PSP-B", "150.00", "USD"},
		{"PSP-B", "1500000", "IDR"},
	}

	for gi, ghost := range ghostRefunds {
		ghostRef := fmt.Sprintf("GHOST-REF-%03d", gi+1)
		amount := parseFloat(ghost.amount)
		fee := amount * 0.02
		net := amount - fee
		settlDate := baseDate.Add(time.Duration(3*24+rng.Intn(48)) * time.Hour)

		switch ghost.psp {
		case "PSP-A":
			pspAEntries = append(pspAEntries, []string{
				fmt.Sprintf("PSPA_GHOST_%03d", gi+1),
				ghostRef,
				ghost.amount,
				fmt.Sprintf("%.2f", fee),
				fmt.Sprintf("%.2f", net),
				"refund",
				"settled",
				settlDate.Format("2006-01-02T15:04:05Z"),
				ghost.currency,
			})
		case "PSP-B":
			pspBEntries = append(pspBEntries, map[string]interface{}{
				"transaction_id": fmt.Sprintf("PSPB-GHOST-%03d", gi+1),
				"external_id":    ghostRef,
				"total_amount":   ghost.amount,
				"processing_fee": fmt.Sprintf("%.2f", fee),
				"payout_amount":  fmt.Sprintf("%.2f", net),
				"txn_type":       "refund",
				"state":          "completed",
				"processed_date": settlDate.Format("2006-01-02 15:04:05"),
				"ccy":            ghost.currency,
			})
		}
	}

	// --- Write files ---
	writeLedgerJSON(ledger, filepath.Join(outputDir, "internal_ledger.json"))
	writePSPACSV(pspAEntries, filepath.Join(outputDir, "psp_a_settlement.csv"))
	writePSPBJSON(pspBEntries, filepath.Join(outputDir, "psp_b_settlement.json"))
	writePSPCXML(pspCEntries, filepath.Join(outputDir, "psp_c_settlement.xml"))

	fmt.Printf("Test data generated successfully in %s/\n", outputDir)
	fmt.Printf("  Internal ledger: %d transactions (70 payments, 30 refunds)\n", len(ledger))
	fmt.Printf("  PSP-A settlement: %d entries (CSV)\n", len(pspAEntries))
	fmt.Printf("  PSP-B settlement: %d entries (JSON)\n", len(pspBEntries))
	fmt.Printf("  PSP-C settlement: %d entries (XML)\n", len(pspCEntries))
	fmt.Println("\nPlanted mismatches:")
	fmt.Println("  - 4 ghost refunds (PSP records with no internal match)")
	fmt.Println("  - 3 amount discrepancies (amounts differ between internal and PSP)")
	fmt.Println("  - 2 duplicate entries (same PSP txn ID appearing twice in PSP-A)")
	fmt.Println("  - 2 orphaned internal records (no corresponding PSP settlement)")
}

func generateCustomerIDs(rng *rand.Rand, count int) []string {
	ids := make([]string, count)
	for i := range ids {
		ids[i] = fmt.Sprintf("CUST-%04d", rng.Intn(9999)+1)
	}
	return ids
}

func pickCurrency(rng *rand.Rand, currencies []string, weights []float64) string {
	r := rng.Float64()
	cumulative := 0.0
	for i, w := range weights {
		cumulative += w
		if r <= cumulative {
			return currencies[i]
		}
	}
	return currencies[len(currencies)-1]
}

func randomAmount(rng *rand.Rand, amountRange [2]float64) string {
	min, max := amountRange[0], amountRange[1]
	amount := min + rng.Float64()*(max-min)
	return fmt.Sprintf("%.2f", amount)
}

func assignPSP(rng *rand.Rand, aCount, bCount, cCount *int) string {
	r := rng.Float64()
	switch {
	case r < 0.6:
		*aCount++
		return "PSP-A"
	case r < 0.9:
		*bCount++
		return "PSP-B"
	default:
		*cCount++
		return "PSP-C"
	}
}

func parseFloat(s string) float64 {
	var f float64
	fmt.Sscanf(s, "%f", &f)
	return f
}

func writeLedgerJSON(ledger []ledgerEntry, path string) {
	data, err := json.MarshalIndent(ledger, "", "  ")
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		panic(err)
	}
}

func writePSPACSV(rows [][]string, path string) {
	f, err := os.Create(path)
	if err != nil {
		panic(err)
	}
	defer f.Close()

	w := csv.NewWriter(f)
	// Header using PSP-A field names
	w.Write([]string{"txn_id", "merchant_ref", "amount", "fee", "net", "type", "status", "settled_at", "currency"})
	for _, row := range rows {
		w.Write(row)
	}
	w.Flush()
}

func writePSPBJSON(entries []map[string]interface{}, path string) {
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		panic(err)
	}
}

func writePSPCXML(entries []xmlTransaction, path string) {
	type xmlRoot struct {
		XMLName      xml.Name         `xml:"SettlementReport"`
		Transactions []xmlTransaction `xml:"Transaction"`
	}
	root := xmlRoot{Transactions: entries}
	data, err := xml.MarshalIndent(root, "", "  ")
	if err != nil {
		panic(err)
	}
	header := []byte(xml.Header)
	if err := os.WriteFile(path, append(header, data...), 0644); err != nil {
		panic(err)
	}
}
