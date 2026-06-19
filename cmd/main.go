package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.uber.org/zap"

	"voice-clone-gateway/internal/client"
	"voice-clone-gateway/internal/config"
	"voice-clone-gateway/internal/database"
	"voice-clone-gateway/internal/handlers"
	"voice-clone-gateway/internal/logger"
	"voice-clone-gateway/internal/queue"
	"voice-clone-gateway/internal/session"
)

func main() {
	cfg := config.Load()

	if err := logger.Init(cfg.LogLevel); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to initialize logger: %v\n", err)
		os.Exit(1)
	}
	defer logger.Sync()

	logger.Log.Info("Starting voice-clone-gateway",
		zap.String("port", cfg.ServerPort),
		zap.String("log_level", cfg.LogLevel),
	)

	if err := database.InitPostgres(cfg); err != nil {
		logger.Log.Fatal("Failed to connect to PostgreSQL", zap.Error(err))
	}
	defer database.ClosePostgres()

	if err := database.InitRedis(cfg); err != nil {
		logger.Log.Fatal("Failed to connect to Redis", zap.Error(err))
	}
	defer database.CloseRedis()
	database.StartPoolMonitor()

	session.InitManager()

	queue.Init(cfg)
	queue.Queue.Start()
	defer queue.Queue.Stop()

	if err := client.InitAudioClient(cfg); err != nil {
		logger.Log.Warn("Failed to connect to audio service", zap.Error(err))
	}
	defer client.CloseAudioClient()

	if err := client.InitTTSClient(cfg); err != nil {
		logger.Log.Warn("Failed to connect to TTS service", zap.Error(err))
	}
	defer client.CloseTTSClient()

	if cfg.LogLevel == "debug" {
		gin.SetMode(gin.DebugMode)
	} else {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(requestLogger())

	r.GET("/metrics", gin.WrapH(promhttp.Handler()))

	httpHandler := handlers.NewHTTPHandler(cfg)
	httpHandler.RegisterRoutes(r)

	wsHandler := handlers.NewWSHandler(cfg)
	wsHandler.RegisterRoutes(r)

	srv := &http.Server{
		Addr:         ":" + cfg.ServerPort,
		Handler:      r,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	go func() {
		logger.Log.Info("Server listening", zap.String("port", cfg.ServerPort))
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Log.Fatal("Server failed", zap.Error(err))
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	logger.Log.Info("Shutting down server...")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		logger.Log.Fatal("Server forced to shutdown", zap.Error(err))
	}

	logger.Log.Info("Server exited")
}

func requestLogger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		path := c.Request.URL.Path
		query := c.Request.URL.RawQuery

		c.Next()

		latency := time.Since(start)
		statusCode := c.Writer.Status()
		clientIP := c.ClientIP()
		method := c.Request.Method

		fields := []zap.Field{
			zap.Int("status", statusCode),
			zap.String("method", method),
			zap.String("path", path),
			zap.String("query", query),
			zap.String("ip", clientIP),
			zap.Duration("latency", latency),
		}

		if len(c.Errors) > 0 {
			fields = append(fields, zap.String("errors", c.Errors.String()))
		}

		switch {
		case statusCode >= 500:
			logger.Log.Error("HTTP request", fields...)
		case statusCode >= 400:
			logger.Log.Warn("HTTP request", fields...)
		default:
			logger.Log.Debug("HTTP request", fields...)
		}
	}
}
