package api

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/skytrade/reconciler/internal/config"
	"github.com/skytrade/reconciler/internal/currency"
	"github.com/skytrade/reconciler/internal/engine"
	"github.com/skytrade/reconciler/internal/ingestion"
	"github.com/skytrade/reconciler/internal/model"
	"github.com/skytrade/reconciler/internal/report"
	"github.com/skytrade/reconciler/internal/store"
)

// Handler holds dependencies for API handlers.
type Handler struct {
	store  *store.Store
	cfg    *config.MatchingConfig
	rates  currency.RateProvider
}

// NewHandler creates a new API handler.
func NewHandler(s *store.Store, cfg *config.MatchingConfig, rates currency.RateProvider) *Handler {
	return &Handler{store: s, cfg: cfg, rates: rates}
}

// UploadLedger handles POST /api/v1/ledger/upload
func (h *Handler) UploadLedger(c *gin.Context) {
	parser := &ingestion.LedgerParser{}
	txns, err := parser.Parse(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to parse ledger: " + err.Error()})
		return
	}

	runID, err := h.store.CreateRun()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create run: " + err.Error()})
		return
	}

	if err := h.store.InsertTransactions(runID, txns); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to store transactions: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":      "ledger uploaded successfully",
		"run_id":       runID,
		"transactions": len(txns),
	})
}

// UploadSettlement handles POST /api/v1/settlement/upload?psp={name}
func (h *Handler) UploadSettlement(c *gin.Context) {
	pspName := c.Query("psp")
	if pspName == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "psp query parameter is required"})
		return
	}

	mapping, ok := h.cfg.PSPMappings[pspName]
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unknown PSP: " + pspName})
		return
	}

	// Determine format from mapping or content type
	var parser ingestion.Parser
	switch mapping.Format {
	case "csv":
		parser = &ingestion.CSVParser{}
	case "json":
		parser = &ingestion.JSONParser{}
	case "xml":
		parser = &ingestion.XMLParser{}
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported format: " + mapping.Format})
		return
	}

	entries, err := parser.Parse(c.Request.Body, pspName, mapping)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to parse settlement: " + err.Error()})
		return
	}

	// Get latest run or create new one
	runID, err := h.store.GetLatestRunID()
	if err != nil {
		runID, err = h.store.CreateRun()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create run: " + err.Error()})
			return
		}
	}

	if err := h.store.InsertSettlementEntries(runID, entries); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to store entries: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "settlement uploaded successfully",
		"run_id":  runID,
		"psp":     pspName,
		"entries": len(entries),
	})
}

// RunReconciliation handles POST /api/v1/reconcile
func (h *Handler) RunReconciliation(c *gin.Context) {
	runID, err := h.store.GetLatestRunID()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "no data loaded yet — upload ledger and settlements first"})
		return
	}

	txns, err := h.store.GetTransactions(runID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load transactions: " + err.Error()})
		return
	}

	entries, err := h.store.GetSettlementEntries(runID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load settlements: " + err.Error()})
		return
	}

	reconciler := engine.NewReconciler(h.cfg, h.rates)
	results := reconciler.Reconcile(txns, entries)
	summary := engine.CalculateSummary(results, h.rates, h.cfg.NormalizeCurrency)

	reconcReport := &model.ReconciliationReport{
		RunID:     runID,
		CreatedAt: timeNow(),
		Summary:   summary,
		Results:   results,
	}

	if err := h.store.SaveResults(runID, reconcReport); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save results: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "reconciliation completed",
		"run_id":  runID,
		"summary": summary,
	})
}

// GetResults handles GET /api/v1/reconcile/:id/results
func (h *Handler) GetResults(c *gin.Context) {
	runID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid run ID"})
		return
	}

	// Load and re-run reconciliation to get full results
	txns, err := h.store.GetTransactions(runID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	entries, err := h.store.GetSettlementEntries(runID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	reconciler := engine.NewReconciler(h.cfg, h.rates)
	results := reconciler.Reconcile(txns, entries)

	// Apply filters
	statusFilter := c.Query("status")
	pspFilter := c.Query("psp")

	var filtered []model.ReconciliationResult
	for _, r := range results {
		if statusFilter != "" && r.MatchStatus != statusFilter {
			continue
		}
		if pspFilter != "" {
			pspMatch := false
			if r.PSPEntry != nil && r.PSPEntry.PSPName == pspFilter {
				pspMatch = true
			}
			if r.InternalTxn != nil && r.InternalTxn.PSPName == pspFilter {
				pspMatch = true
			}
			if !pspMatch {
				continue
			}
		}
		filtered = append(filtered, r)
	}

	c.JSON(http.StatusOK, gin.H{
		"run_id":  runID,
		"count":   len(filtered),
		"results": filtered,
	})
}

// GetSummary handles GET /api/v1/reconcile/:id/summary
func (h *Handler) GetSummary(c *gin.Context) {
	runID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid run ID"})
		return
	}

	summary, err := h.store.GetRunSummary(runID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get summary: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"run_id":  runID,
		"summary": summary,
	})
}

// ExportCSV handles GET /api/v1/reconcile/:id/export?format=csv
func (h *Handler) ExportCSV(c *gin.Context) {
	runID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid run ID"})
		return
	}

	txns, err := h.store.GetTransactions(runID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	entries, err := h.store.GetSettlementEntries(runID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	reconciler := engine.NewReconciler(h.cfg, h.rates)
	results := reconciler.Reconcile(txns, entries)
	summary := engine.CalculateSummary(results, h.rates, h.cfg.NormalizeCurrency)

	reconcReport := &model.ReconciliationReport{
		RunID:     runID,
		CreatedAt: timeNow(),
		Summary:   summary,
		Results:   results,
	}

	c.Header("Content-Type", "text/csv")
	c.Header("Content-Disposition", "attachment; filename=reconciliation_report.csv")
	report.WriteCSVTo(reconcReport, c.Writer)
}

// GetConfig handles GET /api/v1/config
func (h *Handler) GetConfig(c *gin.Context) {
	c.JSON(http.StatusOK, h.cfg)
}

// UpdateConfig handles PUT /api/v1/config
func (h *Handler) UpdateConfig(c *gin.Context) {
	var newCfg config.MatchingConfig
	if err := c.ShouldBindJSON(&newCfg); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid config: " + err.Error()})
		return
	}

	// Update fields
	if newCfg.AmountThresholdAbsolute > 0 {
		h.cfg.AmountThresholdAbsolute = newCfg.AmountThresholdAbsolute
	}
	if newCfg.AmountThresholdPercent > 0 {
		h.cfg.AmountThresholdPercent = newCfg.AmountThresholdPercent
	}
	if newCfg.TimestampToleranceHours > 0 {
		h.cfg.TimestampToleranceHours = newCfg.TimestampToleranceHours
	}
	if newCfg.NormalizeCurrency != "" {
		h.cfg.NormalizeCurrency = newCfg.NormalizeCurrency
	}
	h.cfg.EnableFuzzyMatching = newCfg.EnableFuzzyMatching

	// Update per-PSP CompareNetAmount flags if provided
	if newCfg.PSPMappings != nil {
		for pspName, newMapping := range newCfg.PSPMappings {
			if existing, ok := h.cfg.PSPMappings[pspName]; ok {
				existing.CompareNetAmount = newMapping.CompareNetAmount
				h.cfg.PSPMappings[pspName] = existing
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "config updated",
		"config":  h.cfg,
	})
}
