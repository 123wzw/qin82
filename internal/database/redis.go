package database

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"go.uber.org/zap"
	"voice-clone-gateway/internal/config"
	"voice-clone-gateway/internal/logger"
)

var RedisClient *redis.Client

var (
	redisPoolHits = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "redis_pool_hits_total",
		Help: "Total number of times a connection was found in the pool",
	})
	redisPoolMisses = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "redis_pool_misses_total",
		Help: "Total number of times a connection was not found in the pool",
	})
	redisPoolConns = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "redis_pool_connections",
		Help: "Current number of connections in the pool",
	})
	redisPoolWaitCount = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "redis_pool_wait_count",
		Help: "Total number of times a connection had to wait",
	})
	redisPoolWaitDuration = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "redis_pool_wait_seconds",
		Help: "Total time spent waiting for connections",
	})
)

func InitRedis(cfg *config.Config) error {
	poolSize := cfg.RedisPoolSize
	if poolSize == 0 {
		poolSize = 500
	}
	minIdle := cfg.RedisMinIdle
	if minIdle == 0 {
		minIdle = 50
	}

	RedisClient = redis.NewClient(&redis.Options{
		Addr:         fmt.Sprintf("%s:%s", cfg.RedisHost, cfg.RedisPort),
		Password:     cfg.RedisPassword,
		DB:           cfg.RedisDB,
		PoolSize:     poolSize,
		MinIdleConns: minIdle,
		MaxIdleConns: poolSize,
		PoolTimeout:  2 * time.Second,
		ReadTimeout:  time.Duration(cfg.RequestTimeout) * time.Second,
		WriteTimeout: time.Duration(cfg.RequestTimeout) * time.Second,
		ConnMaxLifetime: 30 * time.Minute,
		ConnMaxIdleTime: 5 * time.Minute,
	})

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.RequestTimeout)*time.Second)
	defer cancel()

	if err := RedisClient.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("ping redis: %w", err)
	}

	logger.Log.Info("Redis connected",
		zap.String("host", cfg.RedisHost),
		zap.String("port", cfg.RedisPort),
	)

	return nil
}

func StartPoolMonitor() {
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			if RedisClient == nil {
				continue
			}
			stats := RedisClient.PoolStats()
			redisPoolConns.Set(float64(stats.TotalConns))
			redisPoolHits.Set(float64(stats.Hits))
			redisPoolMisses.Set(float64(stats.Misses))
			redisPoolWaitCount.Set(float64(stats.WaitCount))
			redisPoolWaitDuration.Set(stats.WaitDuration.Seconds())

			if stats.WaitCount > 0 && stats.TotalConns > 0 {
				waitRatio := float64(stats.WaitCount) / float64(stats.TotalConns)
				if waitRatio > 0.1 {
					logger.Log.Warn("Redis pool contention detected",
						zap.Uint32("total_conns", stats.TotalConns),
						zap.Uint32("idle_conns", stats.IdleConns),
						zap.Uint64("wait_count", stats.WaitCount),
						zap.Float64("wait_ratio", waitRatio),
					)
				}
			}
		}
	}()
	logger.Log.Info("Redis pool monitor started")
}

func CloseRedis() {
	if RedisClient != nil {
		_ = RedisClient.Close()
		logger.Log.Info("Redis connection closed")
	}
}
