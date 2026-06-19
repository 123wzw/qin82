package middleware

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"voice-clone-gateway/internal/config"
	"voice-clone-gateway/internal/database"
	"voice-clone-gateway/internal/logger"
)

const (
	activeRoomsKey = "gateway:active_rooms"
	roomCountKey   = "gateway:room_count"
)

func RateLimitMiddleware(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(cfg.RequestTimeout)*time.Second)
		defer cancel()

		count, err := database.RedisClient.Get(ctx, roomCountKey).Int()
		if err != nil && err != redis.Nil {
			logger.Log.Error("failed to get room count", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal server error"})
			c.Abort()
			return
		}

		if count >= cfg.MaxConcurrentRooms {
			logger.Log.Warn("max concurrent rooms reached",
				zap.Int("current", count),
				zap.Int("max", cfg.MaxConcurrentRooms),
			)
			c.JSON(http.StatusTooManyRequests, gin.H{
				"error": fmt.Sprintf("Maximum concurrent rooms (%d) reached", cfg.MaxConcurrentRooms),
			})
			c.Abort()
			return
		}

		c.Next()
	}
}

func IncrementRoomCount(cfg *config.Config, roomID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.RequestTimeout)*time.Second)
	defer cancel()

	pipe := database.RedisClient.TxPipeline()
	pipe.Incr(ctx, roomCountKey)
	pipe.SAdd(ctx, activeRoomsKey, roomID)
	pipe.Expire(ctx, roomCountKey, 24*time.Hour)

	_, err := pipe.Exec(ctx)
	if err != nil {
		logger.Log.Error("failed to increment room count", zap.Error(err))
		return err
	}

	logger.Log.Info("room count incremented", zap.String("room_id", roomID))
	return nil
}

func DecrementRoomCount(cfg *config.Config, roomID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.RequestTimeout)*time.Second)
	defer cancel()

	pipe := database.RedisClient.TxPipeline()
	pipe.Decr(ctx, roomCountKey)
	pipe.SRem(ctx, activeRoomsKey, roomID)

	_, err := pipe.Exec(ctx)
	if err != nil {
		logger.Log.Error("failed to decrement room count", zap.Error(err))
		return err
	}

	logger.Log.Info("room count decremented", zap.String("room_id", roomID))
	return nil
}

func GetActiveRoomCount(cfg *config.Config) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.RequestTimeout)*time.Second)
	defer cancel()

	count, err := database.RedisClient.Get(ctx, roomCountKey).Int()
	if err == redis.Nil {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return count, nil
}
