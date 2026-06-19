package database

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
	"voice-clone-gateway/internal/config"
	"voice-clone-gateway/internal/logger"
)

var PostgresPool *pgxpool.Pool

func InitPostgres(cfg *config.Config) error {
	connStr := fmt.Sprintf(
		"postgres://%s:%s@%s:%s/%s?sslmode=disable",
		cfg.DBUser,
		cfg.DBPassword,
		cfg.DBHost,
		cfg.DBPort,
		cfg.DBName,
	)

	poolConfig, err := pgxpool.ParseConfig(connStr)
	if err != nil {
		return fmt.Errorf("parse postgres config: %w", err)
	}

	poolConfig.MaxConns = 50
	poolConfig.MinConns = 5
	poolConfig.MaxConnLifetime = 30 * time.Minute
	poolConfig.MaxConnIdleTime = 10 * time.Minute

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.RequestTimeout)*time.Second)
	defer cancel()

	PostgresPool, err = pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return fmt.Errorf("create postgres pool: %w", err)
	}

	if err = PostgresPool.Ping(ctx); err != nil {
		return fmt.Errorf("ping postgres: %w", err)
	}

	logger.Log.Info("PostgreSQL connected",
		zap.String("host", cfg.DBHost),
		zap.String("database", cfg.DBName),
	)

	return nil
}

func ClosePostgres() {
	if PostgresPool != nil {
		PostgresPool.Close()
		logger.Log.Info("PostgreSQL connection closed")
	}
}
