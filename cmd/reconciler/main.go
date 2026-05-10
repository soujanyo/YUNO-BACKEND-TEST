package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/skytrade/reconciler/internal/api"
	"github.com/skytrade/reconciler/internal/config"
	"github.com/skytrade/reconciler/internal/currency"
	"github.com/skytrade/reconciler/internal/engine"
	"github.com/skytrade/reconciler/internal/ingestion"
	"github.com/skytrade/reconciler/internal/model"
	"github.com/skytrade/reconciler/internal/report"
	"github.com/skytrade/reconciler/internal/store"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "reconcile":
		runReconcile(os.Args[2:])
	case "serve":
		runServer(os.Args[2:])
	default:
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`Usage:
  reconciler reconcile [flags]    Run reconciliation on local files
  reconciler serve [flags]        Start the REST API server

Reconcile flags:
  --ledger=<path>     Path to internal ledger JSON file
  --psp-a=<path>      Path to PSP-A settlement CSV file
  --psp-b=<path>      Path to PSP-B settlement JSON file
  --psp-c=<path>      Path to PSP-C settlement XML file
  --config=<path>     Path to config YAML file (optional)
  --output-json=<path>  Path for JSON report output (default: reconciliation_report.json)
  --output-csv=<path>   Path for CSV report output (default: reconciliation_report.csv)

Serve flags:
  --port=<port>       Port to listen on (default: 8080)
  --db=<path>         SQLite database path (default: reconciler.db)
  --config=<path>     Path to config YAML file (optional)`)
}

func runReconcile(args []string) {
	fs := flag.NewFlagSet("reconcile", flag.ExitOnError)
	ledgerPath := fs.String("ledger", "", "Path to internal ledger JSON")
	pspAPath := fs.String("psp-a", "", "Path to PSP-A settlement CSV")
	pspBPath := fs.String("psp-b", "", "Path to PSP-B settlement JSON")
	pspCPath := fs.String("psp-c", "", "Path to PSP-C settlement XML")
	configPath := fs.String("config", "", "Path to config YAML")
	outputJSON := fs.String("output-json", "reconciliation_report.json", "JSON report output path")
	outputCSV := fs.String("output-csv", "reconciliation_report.csv", "CSV report output path")
	fs.Parse(args)

	if *ledgerPath == "" {
		log.Fatal("--ledger is required")
	}

	// Load config
	cfg := config.DefaultMatchingConfig()
	if *configPath != "" {
		var err error
		cfg, err = config.LoadFromYAML(*configPath)
		if err != nil {
			log.Fatalf("Failed to load config: %v", err)
		}
	}

	rates := currency.NewStaticRateProvider()
	ing := ingestion.NewIngestor(cfg)

	// Load internal ledger
	fmt.Println("Loading internal ledger...")
	txns, err := ing.LoadLedger(*ledgerPath)
	if err != nil {
		log.Fatalf("Failed to load ledger: %v", err)
	}
	fmt.Printf("  Loaded %d transactions\n", len(txns))

	// Load PSP settlements
	var allEntries []model.SettlementEntry

	if *pspAPath != "" {
		fmt.Println("Loading PSP-A settlement (CSV)...")
		entries, err := ing.LoadSettlement(*pspAPath, "PSP-A")
		if err != nil {
			log.Fatalf("Failed to load PSP-A: %v", err)
		}
		fmt.Printf("  Loaded %d entries\n", len(entries))
		allEntries = append(allEntries, entries...)
	}

	if *pspBPath != "" {
		fmt.Println("Loading PSP-B settlement (JSON)...")
		entries, err := ing.LoadSettlement(*pspBPath, "PSP-B")
		if err != nil {
			log.Fatalf("Failed to load PSP-B: %v", err)
		}
		fmt.Printf("  Loaded %d entries\n", len(entries))
		allEntries = append(allEntries, entries...)
	}

	if *pspCPath != "" {
		fmt.Println("Loading PSP-C settlement (XML)...")
		entries, err := ing.LoadSettlement(*pspCPath, "PSP-C")
		if err != nil {
			log.Fatalf("Failed to load PSP-C: %v", err)
		}
		fmt.Printf("  Loaded %d entries\n", len(entries))
		allEntries = append(allEntries, entries...)
	}

	if len(allEntries) == 0 {
		log.Fatal("No PSP settlement files provided. Use --psp-a, --psp-b, or --psp-c")
	}

	// Run reconciliation
	fmt.Println("\nRunning reconciliation engine...")
	reconciler := engine.NewReconciler(cfg, rates)
	results := reconciler.Reconcile(txns, allEntries)
	summary := engine.CalculateSummary(results, rates, cfg.NormalizeCurrency)

	reconcReport := &model.ReconciliationReport{
		RunID:     1,
		CreatedAt: time.Now().UTC(),
		Summary:   summary,
		Results:   results,
	}

	// Print console summary
	report.PrintConsoleSummary(reconcReport, os.Stdout)

	// Write JSON report
	if err := report.WriteJSON(reconcReport, *outputJSON); err != nil {
		log.Fatalf("Failed to write JSON report: %v", err)
	}
	fmt.Printf("\nJSON report written to: %s\n", *outputJSON)

	// Write CSV report
	if err := report.WriteCSV(reconcReport, *outputCSV); err != nil {
		log.Fatalf("Failed to write CSV report: %v", err)
	}
	fmt.Printf("CSV report written to: %s\n", *outputCSV)
}

func runServer(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	port := fs.String("port", "8080", "Port to listen on")
	dbPath := fs.String("db", "reconciler.db", "SQLite database path")
	configPath := fs.String("config", "", "Path to config YAML")
	fs.Parse(args)

	// Load config
	cfg := config.DefaultMatchingConfig()
	if *configPath != "" {
		var err error
		cfg, err = config.LoadFromYAML(*configPath)
		if err != nil {
			log.Fatalf("Failed to load config: %v", err)
		}
	}

	// Initialize store
	s, err := store.New(*dbPath)
	if err != nil {
		log.Fatalf("Failed to initialize database: %v", err)
	}
	defer s.Close()

	rates := currency.NewStaticRateProvider()

	// Setup and run router
	router := api.SetupRouter(s, cfg, rates)

	fmt.Printf("Reconciliation API server starting on :%s\n", *port)
	fmt.Printf("  Swagger docs: http://localhost:%s/docs/swagger.yaml\n", *port)
	fmt.Printf("  API base:     http://localhost:%s/api/v1\n", *port)
	fmt.Println("\nEndpoints:")
	fmt.Println("  POST /api/v1/ledger/upload        Upload internal ledger")
	fmt.Println("  POST /api/v1/settlement/upload    Upload PSP settlement (?psp=PSP-A|PSP-B|PSP-C)")
	fmt.Println("  POST /api/v1/reconcile            Run reconciliation")
	fmt.Println("  GET  /api/v1/reconcile/:id/results  Get results (?status=&psp=)")
	fmt.Println("  GET  /api/v1/reconcile/:id/summary  Get summary")
	fmt.Println("  GET  /api/v1/reconcile/:id/export   Export CSV")
	fmt.Println("  GET  /api/v1/config               Get matching config")
	fmt.Println("  PUT  /api/v1/config               Update matching config")

	if err := router.Run(":" + *port); err != nil {
		log.Fatalf("Server failed: %v", err)
	}
}
