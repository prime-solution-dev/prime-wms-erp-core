package routes

import (
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// RegisterMetrics adds GET /metrics for Prometheus to scrape.
// Call it BEFORE middleware.RegisterMiddlewares (same as /healthz) to keep it outside auth and request logging.
func RegisterMetrics(engine *gin.Engine) {
	engine.GET("/metrics", gin.WrapH(promhttp.Handler()))
}
