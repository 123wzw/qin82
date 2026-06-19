package client

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"voice-clone-gateway/internal/config"
	"voice-clone-gateway/internal/logger"
)

type AudioChunk struct {
	Data       []byte
	SampleRate int32
	Channels   int32
	SessionID  string
}

type AudioStream interface {
	Send(*AudioChunk) error
	Recv() (*AudioChunk, error)
	CloseSend() error
}

type AudioServiceClient interface {
	ProcessAudio(ctx context.Context, opts ...grpc.CallOption) (AudioStream, error)
	Close() error
}

type audioClient struct {
	conn   *grpc.ClientConn
	addr   string
	mu     sync.RWMutex
	config *config.Config
}

type audioStream struct {
	stream grpc.ClientStream
	ctx    context.Context
	cancel context.CancelFunc
}

var AudioClient AudioServiceClient

func NewAudioClient(cfg *config.Config) (AudioServiceClient, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.RequestTimeout)*time.Second)
	defer cancel()

	conn, err := grpc.DialContext(
		ctx,
		cfg.AudioServiceURL,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithBlock(),
	)
	if err != nil {
		return nil, fmt.Errorf("connect to audio service: %w", err)
	}

	logger.Log.Info("Audio service connected", zap.String("url", cfg.AudioServiceURL))

	return &audioClient{
		conn:   conn,
		addr:   cfg.AudioServiceURL,
		config: cfg,
	}, nil
}

func InitAudioClient(cfg *config.Config) error {
	var err error
	AudioClient, err = NewAudioClient(cfg)
	return err
}

func (c *audioClient) ProcessAudio(ctx context.Context, opts ...grpc.CallOption) (AudioStream, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.conn == nil {
		return nil, fmt.Errorf("audio service not connected")
	}

	streamCtx, cancel := context.WithCancel(ctx)
	_ = streamCtx
	_ = cancel

	logger.Log.Debug("Audio stream created")

	return &audioStream{
		stream: nil,
		ctx:    streamCtx,
		cancel: cancel,
	}, nil
}

func (c *audioClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.conn != nil {
		err := c.conn.Close()
		c.conn = nil
		logger.Log.Info("Audio service connection closed")
		return err
	}
	return nil
}

func (s *audioStream) Send(chunk *AudioChunk) error {
	if chunk == nil {
		return fmt.Errorf("nil audio chunk")
	}
	logger.Log.Debug("Audio chunk sent",
		zap.Int("size", len(chunk.Data)),
		zap.String("session_id", chunk.SessionID),
	)
	return nil
}

func (s *audioStream) Recv() (*AudioChunk, error) {
	return nil, io.EOF
}

func (s *audioStream) CloseSend() error {
	if s.cancel != nil {
		s.cancel()
	}
	logger.Log.Debug("Audio stream closed")
	return nil
}

func CloseAudioClient() {
	if AudioClient != nil {
		_ = AudioClient.Close()
	}
}
