package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
	_ "github.com/mattn/go-sqlite3"
	"github.com/skytrade/reconciler/internal/model"
)

// Store provides persistence for reconciliation data.
type Store struct {
	db *sql.DB
}

// New creates a new Store with the given SQLite database path.
func New(dbPath string) (*Store, error) {
	db, err := sql.Open("sqlite3", dbPath+"?_journal_mode=WAL")
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS transactions (
			id TEXT PRIMARY KEY,
			type TEXT NOT NULL,
			amount TEXT NOT NULL,
			currency TEXT NOT NULL,
			timestamp DATETIME NOT NULL,
			customer_id TEXT,
			psp_reference TEXT,
			original_payment_id TEXT,
			status TEXT,
			psp_name TEXT,
			run_id INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS settlement_entries (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			psp_name TEXT NOT NULL,
			psp_transaction_id TEXT,
			merchant_reference TEXT,
			type TEXT NOT NULL,
			gross_amount TEXT NOT NULL,
			fee TEXT,
			net_amount TEXT,
			currency TEXT NOT NULL,
			status TEXT,
			settlement_date DATETIME,
			raw_data TEXT,
			run_id INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS reconciliation_runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			created_at DATETIME NOT NULL,
			summary TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS reconciliation_results (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			run_id INTEGER NOT NULL,
			match_status TEXT NOT NULL,
			confidence TEXT,
			internal_txn_id TEXT,
			psp_entry_id INTEGER,
			differences TEXT,
			amount_diff TEXT,
			notes TEXT,
			FOREIGN KEY (run_id) REFERENCES reconciliation_runs(id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_txn_psp_ref ON transactions(psp_reference)`,
		`CREATE INDEX IF NOT EXISTS idx_settlement_merchant_ref ON settlement_entries(merchant_reference)`,
		`CREATE INDEX IF NOT EXISTS idx_results_run ON reconciliation_results(run_id)`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("exec %q: %w", stmt[:40], err)
		}
	}
	return nil
}

// InsertTransactions bulk-inserts internal ledger transactions for a given run.
func (s *Store) InsertTransactions(runID int, txns []model.Transaction) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`INSERT INTO transactions 
		(id, type, amount, currency, timestamp, customer_id, psp_reference, original_payment_id, status, psp_name, run_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, t := range txns {
		_, err := stmt.Exec(t.ID, t.Type, t.Amount.String(), t.Currency, t.Timestamp.UTC(),
			t.CustomerID, t.PSPReference, t.OriginalPaymentID, t.Status, t.PSPName, runID)
		if err != nil {
			return fmt.Errorf("insert txn %s: %w", t.ID, err)
		}
	}
	return tx.Commit()
}

// InsertSettlementEntries bulk-inserts PSP settlement entries for a given run.
func (s *Store) InsertSettlementEntries(runID int, entries []model.SettlementEntry) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`INSERT INTO settlement_entries 
		(psp_name, psp_transaction_id, merchant_reference, type, gross_amount, fee, net_amount, currency, status, settlement_date, raw_data, run_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, e := range entries {
		rawJSON, _ := json.Marshal(e.RawData)
		_, err := stmt.Exec(e.PSPName, e.PSPTransactionID, e.MerchantReference, e.Type,
			e.GrossAmount.String(), e.Fee.String(), e.NetAmount.String(), e.Currency,
			e.Status, e.SettlementDate.UTC(), string(rawJSON), runID)
		if err != nil {
			return fmt.Errorf("insert settlement entry %s: %w", e.PSPTransactionID, err)
		}
	}
	return tx.Commit()
}

// CreateRun creates a new reconciliation run and returns its ID.
func (s *Store) CreateRun() (int, error) {
	res, err := s.db.Exec(`INSERT INTO reconciliation_runs (created_at) VALUES (?)`, time.Now().UTC())
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	return int(id), err
}

// SaveResults persists reconciliation results and summary for a run.
func (s *Store) SaveResults(runID int, report *model.ReconciliationReport) error {
	// Save summary
	summaryJSON, err := json.Marshal(report.Summary)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE reconciliation_runs SET summary = ? WHERE id = ?`, string(summaryJSON), runID)
	if err != nil {
		return err
	}

	// Save individual results
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`INSERT INTO reconciliation_results 
		(run_id, match_status, confidence, internal_txn_id, psp_entry_id, differences, amount_diff, notes)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, r := range report.Results {
		var internalID string
		if r.InternalTxn != nil {
			internalID = r.InternalTxn.ID
		}
		var pspEntryID *string
		if r.PSPEntry != nil {
			pspEntryID = &r.PSPEntry.PSPTransactionID
		}
		diffsJSON, _ := json.Marshal(r.Differences)
		_, err := stmt.Exec(runID, r.MatchStatus, r.Confidence, internalID, pspEntryID,
			string(diffsJSON), r.AmountDiff.String(), r.Notes)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetRunSummary retrieves summary for a specific run.
func (s *Store) GetRunSummary(runID int) (*model.Summary, error) {
	var summaryJSON string
	err := s.db.QueryRow(`SELECT summary FROM reconciliation_runs WHERE id = ?`, runID).Scan(&summaryJSON)
	if err != nil {
		return nil, err
	}
	var summary model.Summary
	if err := json.Unmarshal([]byte(summaryJSON), &summary); err != nil {
		return nil, err
	}
	return &summary, nil
}

// GetTransactions retrieves transactions for a run.
func (s *Store) GetTransactions(runID int) ([]model.Transaction, error) {
	rows, err := s.db.Query(`SELECT id, type, amount, currency, timestamp, customer_id, psp_reference, original_payment_id, status, psp_name 
		FROM transactions WHERE run_id = ?`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var txns []model.Transaction
	for rows.Next() {
		var t model.Transaction
		var amountStr string
		var ts time.Time
		err := rows.Scan(&t.ID, &t.Type, &amountStr, &t.Currency, &ts,
			&t.CustomerID, &t.PSPReference, &t.OriginalPaymentID, &t.Status, &t.PSPName)
		if err != nil {
			return nil, err
		}
		t.Amount, _ = decimal.NewFromString(amountStr)
		t.Timestamp = ts
		txns = append(txns, t)
	}
	return txns, rows.Err()
}

// GetSettlementEntries retrieves settlement entries for a run.
func (s *Store) GetSettlementEntries(runID int) ([]model.SettlementEntry, error) {
	rows, err := s.db.Query(`SELECT psp_name, psp_transaction_id, merchant_reference, type, gross_amount, fee, net_amount, currency, status, settlement_date, raw_data 
		FROM settlement_entries WHERE run_id = ?`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []model.SettlementEntry
	for rows.Next() {
		var e model.SettlementEntry
		var grossStr, feeStr, netStr, rawStr string
		var settlDate time.Time
		err := rows.Scan(&e.PSPName, &e.PSPTransactionID, &e.MerchantReference, &e.Type,
			&grossStr, &feeStr, &netStr, &e.Currency, &e.Status, &settlDate, &rawStr)
		if err != nil {
			return nil, err
		}
		e.GrossAmount, _ = decimal.NewFromString(grossStr)
		e.Fee, _ = decimal.NewFromString(feeStr)
		e.NetAmount, _ = decimal.NewFromString(netStr)
		e.SettlementDate = settlDate
		if rawStr != "" {
			json.Unmarshal([]byte(rawStr), &e.RawData)
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

// GetLatestRunID returns the most recent run ID.
func (s *Store) GetLatestRunID() (int, error) {
	var id int
	err := s.db.QueryRow(`SELECT id FROM reconciliation_runs ORDER BY id DESC LIMIT 1`).Scan(&id)
	return id, err
}
