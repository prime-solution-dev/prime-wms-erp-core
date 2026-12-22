package main

import (
	"log"
	"net/http"
	_ "net/http/pprof"

	"prime-erp-core/config"
	"prime-erp-core/internal/cronjob"
	"prime-erp-core/internal/middleware"
	"prime-erp-core/internal/routes"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
)

func main() {

	err := godotenv.Load()
	if err != nil {
		log.Fatal("Error loading .env file ")
	}
	cronjob.AutoStartCronJobs()

	// Initialize endpoint constants after loading .env
	config.Initialize()

	// pprof :6060 for Grafana Alloy to pull into Pyroscope (do not publish this port to the host)
	go startPprofServer()

	ginEngine := gin.Default()

	routes.RegisterHealthz(ginEngine)
	routes.RegisterMetrics(ginEngine)
	middleware.RegisterMiddlewares(ginEngine)

	routes.RegisterRoutes(ginEngine)

	port := "9115"
	log.Printf("Starting server on port %s\n", port)
	if err := ginEngine.Run(":" + port); err != nil {
		log.Fatalf("Could not start server: %s\n", err)
	}
}

func startPprofServer() {
	addr := ":6060"
	log.Printf("pprof server running on %s\n", addr)
	if err := http.ListenAndServe(addr, nil); err != nil {
		log.Printf("pprof server stopped: %v", err)
	}
}
