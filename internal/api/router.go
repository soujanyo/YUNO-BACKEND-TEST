package api

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/skytrade/reconciler/internal/config"
	"github.com/skytrade/reconciler/internal/currency"
	"github.com/skytrade/reconciler/internal/store"
)

// timeNow is a helper for getting current time (allows testing).
func timeNow() time.Time {
	return time.Now().UTC()
}

// SetupRouter creates and configures the Gin router with all API routes.
func SetupRouter(s *store.Store, cfg *config.MatchingConfig, rates currency.RateProvider) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery())

	h := NewHandler(s, cfg, rates)

	v1 := r.Group("/api/v1")
	{
		v1.POST("/ledger/upload", h.UploadLedger)
		v1.POST("/settlement/upload", h.UploadSettlement)
		v1.POST("/reconcile", h.RunReconciliation)
		v1.GET("/reconcile/:id/results", h.GetResults)
		v1.GET("/reconcile/:id/summary", h.GetSummary)
		v1.GET("/reconcile/:id/export", h.ExportCSV)
		v1.GET("/config", h.GetConfig)
		v1.PUT("/config", h.UpdateConfig)
	}

	// Serve swagger spec as static file
	r.StaticFile("/docs/swagger.yaml", "./docs/swagger.yaml")

	return r
}
