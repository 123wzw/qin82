package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"voice-clone-gateway/internal/config"
	"voice-clone-gateway/internal/database"
	"voice-clone-gateway/internal/logger"
)

const (
	taskQueueKey = "gateway:audio_tasks"
)

type AudioTask struct {
	RoomID      string `json:"room_id"`
	UserID      int64  `json:"user_id"`
	AudioChunk  []byte `json:"audio_chunk"`
	Priority    int    `json:"priority"`
	Sequence    int32  `json:"sequence"`
	Timestamp   int64  `json:"timestamp"`
}

type TaskHandler func(ctx context.Context, task *AudioTask) error

type TaskQueue struct {
	cfg       *config.Config
	handlers  []TaskHandler
	workerNum int
	wg        sync.WaitGroup
	stopCh    chan struct{}
}

var Queue *TaskQueue

func NewTaskQueue(cfg *config.Config, workerNum int) *TaskQueue {
	return &TaskQueue{
		cfg:       cfg,
		handlers:  make([]TaskHandler, 0),
		workerNum: workerNum,
		stopCh:    make(chan struct{}),
	}
}

func Init(cfg *config.Config) {
	Queue = NewTaskQueue(cfg, cfg.WorkerPoolSize)
}

func (tq *TaskQueue) RegisterHandler(handler TaskHandler) {
	tq.handlers = append(tq.handlers, handler)
}

func (tq *TaskQueue) Start() {
	for i := 0; i < tq.workerNum; i++ {
		tq.wg.Add(1)
		go tq.worker(i)
	}
	logger.Log.Info("task queue started", zap.Int("workers", tq.workerNum))
}

func (tq *TaskQueue) Stop() {
	close(tq.stopCh)
	tq.wg.Wait()
	logger.Log.Info("task queue stopped")
}

func (tq *TaskQueue) worker(id int) {
	defer tq.wg.Done()

	logger.Log.Debug("worker started", zap.Int("worker_id", id))

	for {
		select {
		case <-tq.stopCh:
			logger.Log.Debug("worker stopping", zap.Int("worker_id", id))
			return
		default:
			task, err := tq.popTask()
			if err != nil {
				if err != redis.Nil {
					logger.Log.Error("failed to pop task", zap.Error(err))
				}
				time.Sleep(100 * time.Millisecond)
				continue
			}

			if task != nil {
				tq.processTask(task)
			}
		}
	}
}

func (tq *TaskQueue) popTask() (*AudioTask, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(tq.cfg.RequestTimeout)*time.Second)
	defer cancel()

	result, err := database.RedisClient.BLMPop(ctx, 1*time.Second, "MIN", 1, taskQueueKey).Result()
	if err != nil {
		if err == redis.Nil {
			return nil, err
		}
		return nil, fmt.Errorf("blmpop task: %w", err)
	}

	if len(result.Values) == 0 {
		return nil, redis.Nil
	}

	data, ok := result.Values[0].(string)
	if !ok {
		return nil, fmt.Errorf("invalid task data type")
	}

	var task AudioTask
	if err = json.Unmarshal([]byte(data), &task); err != nil {
		return nil, fmt.Errorf("unmarshal task: %w", err)
	}

	return &task, nil
}

func (tq *TaskQueue) processTask(task *AudioTask) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	logger.Log.Debug("processing task",
		zap.String("room_id", task.RoomID),
		zap.Int32("sequence", task.Sequence),
	)

	for _, handler := range tq.handlers {
		if err := handler(ctx, task); err != nil {
			logger.Log.Error("task handler error",
				zap.String("room_id", task.RoomID),
				zap.Int32("sequence", task.Sequence),
				zap.Error(err),
			)
		}
	}
}

func (tq *TaskQueue) PushTask(task *AudioTask) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(tq.cfg.RequestTimeout)*time.Second)
	defer cancel()

	data, err := json.Marshal(task)
	if err != nil {
		return fmt.Errorf("marshal task: %w", err)
	}

	err = database.RedisClient.LPush(ctx, taskQueueKey, data).Err()
	if err != nil {
		return fmt.Errorf("push task to queue: %w", err)
	}

	logger.Log.Debug("task pushed",
		zap.String("room_id", task.RoomID),
		zap.Int32("sequence", task.Sequence),
	)
	return nil
}

func PushTask(task *AudioTask) error {
	if Queue == nil {
		return fmt.Errorf("task queue not initialized")
	}
	return Queue.PushTask(task)
}
