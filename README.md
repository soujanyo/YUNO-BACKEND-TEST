# SkyTrade Multi-Ledger Reconciliation Engine

A Go backend service that automatically detects ghost refunds, amount mismatches, duplicate transactions, and orphaned records between SkyTrade's internal transaction ledger and settlement reports from multiple Payment Service Providers (PSPs).

## Architecture

```
┌─────────────────────────────────────────────────────────────────────┐
│                        CLI / REST API (Gin)                          │
├─────────────────────────────────────────────────────────────────────┤
│                                                                     │
│  ┌──────────────┐   ┌──────────────────┐   ┌──────────────────┐   │
│  │  Ingestion   │   │  Reconciliation  │   │     Report       │   │
│  │              │   │     Engine       │   │   Generation     │   │
│  │ CSV Parser   │   │                  │   │                  │   │
│  │ JSON Parser  │──▶│ Pass 1: Index    │──▶│ Console Summary  │   │
│  │ XML Parser   │   │ Pass 2: Match ID │   │ JSON Report      │   │
│  │ Ledger Parser│   │ Pass 3: Classify │   │ CSV Export       │   │
│  └──────────────┘   │ Pass 4: Unmatch  │   └──────────────────┘   │
│                      │ Pass 4b: Fuzzy   │                          │
│  ┌──────────────┐   │ Pass 5: Dupes    │   ┌──────────────────┐   │
│  │   Config     │   └──────────────────┘   │     Store        │   │
│  │              │                          │   (SQLite)       │   │
│  │ PSP Mappings │   ┌──────────────────┐   └──────────────────┘   │
│  │ Match Rules  │   │    Currency      │                          │
│  │ YAML Config  │   │ Rate Provider    │                          │
│  └──────────────┘   └──────────────────┘                          │
└─────────────────────────────────────────────────────────────────────┘
```

## Quick Start

### Prerequisites

- Go 1.21+ installed
- CGO enabled (required for SQLite: `export CGO_ENABLED=1`)

### Build

```bash
# Clone and enter the project directory
cd test-folder

# Download dependencies
go mod tidy

# Build the binary
go build -o reconciler ./cmd/reconciler
```

### Generate Test Data

```bash
go run scripts/generate_testdata.go
```

This creates realistic test data in `internal/testdata/`:
- `internal_ledger.json` — 100 transactions (70 payments, 30 refunds)
- `psp_a_settlement.csv` — ~60 PSP-A entries (CSV format)
- `psp_b_settlement.json` — ~30 PSP-B entries (JSON format)
- `psp_c_settlement.xml` — ~10 PSP-C entries (XML format)

With deliberately planted mismatches:
- **4 ghost refunds** — PSP records with no internal match
- **3 amount discrepancies** — matching IDs but different amounts
- **2 duplicate entries** — same PSP txn ID appearing twice
- **2 orphaned records** — internal records with no PSP settlement

### Run Reconciliation (CLI Mode)

```bash
./reconciler reconcile \
  --ledger=internal/testdata/internal_ledger.json \
  --psp-a=internal/testdata/psp_a_settlement.csv \
  --psp-b=internal/testdata/psp_b_settlement.json \
  --psp-c=internal/testdata/psp_c_settlement.xml \
  --config=config.yaml
```

This produces:
1. A formatted summary table printed to console
2. `reconciliation_report.json` — detailed JSON report
3. `reconciliation_report.csv` — CSV export for Excel/sheets

### Run API Server

```bash
./reconciler serve --port=8080 --config=config.yaml
```

Then use the API:

```bash
# 1. Upload internal ledger
curl -X POST http://localhost:8080/api/v1/ledger/upload \
  -H "Content-Type: application/json" \
  -d @internal/testdata/internal_ledger.json

# 2. Upload PSP settlements
curl -X POST "http://localhost:8080/api/v1/settlement/upload?psp=PSP-A" \
  -H "Content-Type: text/csv" \
  --data-binary @internal/testdata/psp_a_settlement.csv

curl -X POST "http://localhost:8080/api/v1/settlement/upload?psp=PSP-B" \
  -H "Content-Type: application/json" \
  -d @internal/testdata/psp_b_settlement.json

curl -X POST "http://localhost:8080/api/v1/settlement/upload?psp=PSP-C" \
  -H "Content-Type: application/xml" \
  --data-binary @internal/testdata/psp_c_settlement.xml

# 3. Run reconciliation
curl -X POST http://localhost:8080/api/v1/reconcile

# 4. Get results (with filters)
curl "http://localhost:8080/api/v1/reconcile/1/results?status=missing_internal"
curl "http://localhost:8080/api/v1/reconcile/1/results?psp=PSP-B&status=discrepancy"

# 5. Get summary
curl http://localhost:8080/api/v1/reconcile/1/summary

# 6. Export CSV
curl -o report.csv http://localhost:8080/api/v1/reconcile/1/export

# 7. View/update config
curl http://localhost:8080/api/v1/config
curl -X PUT http://localhost:8080/api/v1/config \
  -H "Content-Type: application/json" \
  -d '{"amount_threshold_absolute": 1.00, "enable_fuzzy_matching": true}'
```

API documentation (OpenAPI 3.0): `http://localhost:8080/docs/swagger.yaml`

## How the Matching Algorithm Works

The reconciliation engine uses a **5-pass algorithm**:

### Pass 1 — Build Lookup Indexes
Creates hash maps for O(1) lookups:
- Internal transactions indexed by `psp_reference`
- Settlement entries indexed by `merchant_reference`

### Pass 2 — Match by Identifier
For each settlement entry, looks up the corresponding internal transaction by reference (case-insensitive, whitespace-trimmed). This is the primary, high-confidence matching strategy.

### Pass 3 — Classify Matched Pairs
For each matched pair, compares:
- **Amount**: Converts to common currency if needed, applies configurable threshold (absolute + percentage). The `compare_net_amount` flag per PSP determines whether to compare gross or net amount.
- **Type**: payment vs refund
- **Timestamp**: Applies configurable tolerance window

Results in either `matched` or `discrepancy` status.

### Pass 4 — Identify Unmatched
- Settlement entries with no internal match → `missing_internal` (ghost refunds!)
- Internal transactions with no PSP match → `missing_psp` (orphaned records)

### Pass 4b — Fallback Fuzzy Matching
For remaining unmatched entries (when `enable_fuzzy_matching: true`), attempts matching by:
- Same transaction type
- Amount within threshold (after currency conversion)
- Timestamp within tolerance window

Matches from this pass are flagged with `confidence: low` so analysts can review them with appropriate skepticism.

### Pass 5 — Detect Duplicates
Scans for:
- Same PSP transaction ID appearing multiple times in settlement reports
- Same reference + amount combination appearing multiple times in internal ledger

## Configuration

Configuration via `config.yaml` (or `PUT /api/v1/config` at runtime):

```yaml
# Amount matching thresholds (BOTH must be exceeded to flag as discrepancy)
amount_threshold_absolute: 0.50   # Max absolute difference in settlement currency
amount_threshold_percent: 1.0     # Max percentage difference

# Timestamp matching
timestamp_tolerance_hours: 48     # Max hours difference between txn and settlement dates

# Aggregation
normalize_currency: "USD"         # Currency for summary totals

# Fuzzy matching
enable_fuzzy_matching: true       # Enable Pass 4b fallback matching
```

### Per-PSP Fee Handling

Each PSP mapping has a `compare_net_amount` flag:

```yaml
psp_mappings:
  PSP-C:
    compare_net_amount: true   # Compare net amount (after fees) instead of gross
```

**Default: `false`** (compare gross amount, since internal system records customer-facing amounts).  
**Set to `true`** for PSPs that deduct fees from refund amounts, where the net amount is what the internal system actually records.

## Multi-Currency Support

The engine handles transactions in SGD, MYR, IDR, and USD:
- Automatically detects when amounts are in different currencies
- Applies exchange rate conversion before comparing amounts
- Reports discrepancies aggregated in a configurable normalized currency (default: USD)

Exchange rates are currently hardcoded via `StaticRateProvider` (behind an interface). To integrate a live API:

1. Implement the `currency.RateProvider` interface:
```go
type RateProvider interface {
    Convert(amount decimal.Decimal, from, to string) (decimal.Decimal, error)
    Rate(from, to string) (decimal.Decimal, error)
}
```

2. Swap the provider in `cmd/reconciler/main.go`:
```go
// rates := currency.NewStaticRateProvider()
rates := currency.NewLiveRateProvider("YOUR_API_KEY")
```

## Project Structure

```
cmd/reconciler/main.go           Entry point (CLI + API server modes)
internal/
  model/models.go                Domain types (Transaction, SettlementEntry, etc.)
  config/psp_mappings.go         Per-PSP field mapping definitions
  config/rules.go                Matching rules config (thresholds, tolerances)
  ingestion/parser.go            Parser interface
  ingestion/csv_parser.go        CSV format parser (PSP-A)
  ingestion/json_parser.go       JSON format parser (PSP-B)
  ingestion/xml_parser.go        XML format parser (PSP-C)
  ingestion/ledger_parser.go     Internal ledger parser
  ingestion/normalizer.go        Date/type/status normalization
  ingestion/ingestor.go          Orchestrator (auto-format detection)
  engine/reconciler.go           Core 5-pass matching algorithm
  engine/summary.go              Statistics calculator
  currency/rates.go              Exchange rate interface + static provider
  report/console.go              Console summary table printer
  report/json_report.go          JSON report generator
  report/csv_report.go           CSV export generator
  api/router.go                  Gin router setup
  api/handlers.go                REST API endpoint handlers
  store/store.go                 SQLite persistence layer
  testdata/                      Generated test fixtures
scripts/generate_testdata.go     Test data generation script
config.yaml                      Default matching configuration
docs/swagger.yaml                OpenAPI 3.0 API specification
```

## What I'd Improve With More Time

1. **Streaming/Batched Matching** — Current design loads all data in-memory. For SkyTrade's ~15K daily transactions this is fine, but for 100K+ transactions the matching should be batched or streamed to avoid memory pressure.

2. **Live Exchange Rate API** — Replace the static rate provider with a real-time API (e.g., exchangerate.host, Open Exchange Rates) with caching and fallback to historical rates based on the settlement date.

3. **Webhook Notifications** — Notify stakeholders when a reconciliation run completes or when high-severity discrepancies (ghost refunds above a threshold) are detected.

4. **Historical Trending** — Track match rates and discrepancy amounts over time to detect degradation patterns (e.g., a PSP that's getting worse at returning merchant references).

5. **Automated Scheduling** — Cron-based automated runs when PSP settlement files arrive (via file watcher or S3 event triggers).

6. **Authentication & RBAC** — Add API key or JWT authentication with role-based access (finance team vs engineering vs read-only auditors).

7. **Database Migration** — Replace SQLite with PostgreSQL for production deployments with concurrent access requirements. Use a migration tool (e.g., golang-migrate) for versioned schema changes.

8. **Per-PSP Matching Thresholds** — Allow different amount thresholds and timestamp tolerances per PSP in config (some PSPs settle in 24h, others in 72h).

9. **Cross-PSP Refund Routing** — Handle refunds processed by a different PSP than the original payment (e.g., refund via PSP-B for a payment originally processed by PSP-A).

10. **API Pagination & Run History** — Add `?page=1&limit=50` pagination on GET /results for large datasets, and `GET /api/v1/reconcile/runs` to list all historical reconciliation runs with summary stats.

11. **Graceful Shutdown & Metrics** — Add `signal.NotifyContext` for clean server shutdown with in-flight request draining, and Prometheus `/metrics` endpoint for monitoring reconciliation run counts, durations, and discrepancy rates.
