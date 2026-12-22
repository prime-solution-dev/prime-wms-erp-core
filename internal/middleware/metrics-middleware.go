package middleware

import (
	"context"
	"runtime/pprof"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// จำนวน request และเวลาที่ใช้ แยกตาม method, route และ status
// RAM / CPU / goroutine / GC ของทั้ง process มาจาก collector ตั้งต้นของ client_golang อยู่แล้ว
var httpRequestDuration = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "http_request_duration_seconds",
		Help:    "HTTP request duration in seconds by method, route and status.",
		Buckets: prometheus.DefBuckets,
	},
	[]string{"method", "route", "status"},
)

var httpRequestsInFlight = promauto.NewGauge(
	prometheus.GaugeOpts{
		Name: "http_requests_in_flight",
		Help: "Number of HTTP requests currently being served.",
	},
)

func MetricsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		httpRequestsInFlight.Inc()

		// ใช้ route pattern (/authen/:id) ไม่ใช่ URL จริง เพื่อไม่ให้จำนวน series บวม
		route := c.FullPath()
		if route == "" {
			route = "unmatched"
		}

		// ติดป้าย route ให้ CPU profile เพื่อให้ Pyroscope แยก CPU ตาม route ได้
		pprof.Do(c.Request.Context(), pprof.Labels("route", route), func(ctx context.Context) {
			c.Request = c.Request.WithContext(ctx)
			c.Next()
		})

		httpRequestsInFlight.Dec()

		httpRequestDuration.
			WithLabelValues(c.Request.Method, route, strconv.Itoa(c.Writer.Status())).
			Observe(time.Since(start).Seconds())
	}
}
