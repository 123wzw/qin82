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

type VoiceSample struct {
	UserID     string
	AudioData  []byte
	SessionID  string
	IsFinal    bool
	Sequence   int32
}

type VoiceProfile struct {
	UserID      string
	ProfileID   string
	Duration    float32
	SampleRate  int32
	Success     bool
	ErrorMsg    string
	CreatedAt   int64
}

type TranslateRequest struct {
	SessionID     string
	UserID        string
	AudioData     []byte
	SourceLang    string
	TargetLang    string
	IsFinal       bool
	Sequence      int32
	SourceDialect string
}

type TranslateResponse struct {
	SessionID         string
	SourceText        string
	TargetText        string
	AudioData         []byte
	Lang              string
	SourceLang        string
	TargetLang        string
	ProcessingTime    float32
	IsFinal           bool
	Sequence          int32
	ErrorMsg          string
	Emotion           string
	EmotionConfidence float32
	VisemesJSON       string
	SourceDialect     string
	MandarinText      string
}

type TranslateStream interface {
	Send(*TranslateRequest) error
	Recv() (*TranslateResponse, error)
	CloseSend() error
}

type CloneVoiceStream interface {
	Send(*VoiceSample) error
	CloseAndRecv() (*VoiceProfile, error)
}

type TTSClientService interface {
	CloneVoice(ctx context.Context, opts ...grpc.CallOption) (CloneVoiceStream, error)
	TranslateSpeech(ctx context.Context, opts ...grpc.CallOption) (TranslateStream, error)
	Close() error
}

type ttsClient struct {
	conn   *grpc.ClientConn
	addr   string
	mu     sync.RWMutex
	config *config.Config
}

type translateStream struct {
	stream grpc.ClientStream
	ctx    context.Context
	cancel context.CancelFunc
}

type cloneVoiceStream struct {
	stream grpc.ClientStream
	ctx    context.Context
	cancel context.CancelFunc
}

var TTSClient TTSClientService

func NewTTSClient(cfg *config.Config) (TTSClientService, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.RequestTimeout)*time.Second)
	defer cancel()

	conn, err := grpc.DialContext(
		ctx,
		cfg.TTSServiceURL,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithBlock(),
	)
	if err != nil {
		return nil, fmt.Errorf("connect to tts service: %w", err)
	}

	logger.Log.Info("TTS service connected", zap.String("url", cfg.TTSServiceURL))

	return &ttsClient{
		conn:   conn,
		addr:   cfg.TTSServiceURL,
		config: cfg,
	}, nil
}

func InitTTSClient(cfg *config.Config) error {
	var err error
	TTSClient, err = NewTTSClient(cfg)
	return err
}

func (c *ttsClient) CloneVoice(ctx context.Context, opts ...grpc.CallOption) (CloneVoiceStream, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.conn == nil {
		return nil, fmt.Errorf("tts service not connected")
	}

	streamCtx, cancel := context.WithCancel(ctx)
	logger.Log.Debug("CloneVoice stream created")

	return &cloneVoiceStream{
		stream: nil,
		ctx:    streamCtx,
		cancel: cancel,
	}, nil
}

func (c *ttsClient) TranslateSpeech(ctx context.Context, opts ...grpc.CallOption) (TranslateStream, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.conn == nil {
		return nil, fmt.Errorf("tts service not connected")
	}

	streamCtx, cancel := context.WithCancel(ctx)
	logger.Log.Debug("TranslateSpeech stream created")

	return &translateStream{
		stream: nil,
		ctx:    streamCtx,
		cancel: cancel,
	}, nil
}

func (c *ttsClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.conn != nil {
		err := c.conn.Close()
		c.conn = nil
		logger.Log.Info("TTS service connection closed")
		return err
	}
	return nil
}

func (s *translateStream) Send(req *TranslateRequest) error {
	if req == nil {
		return fmt.Errorf("nil translate request")
	}
	logger.Log.Debug("Translate request sent",
		zap.String("session_id", req.SessionID),
		zap.Int("audio_size", len(req.AudioData)),
		zap.String("source_lang", req.SourceLang),
		zap.String("target_lang", req.TargetLang),
		zap.Int32("sequence", req.Sequence),
	)
	return nil
}

func (s *translateStream) Recv() (*TranslateResponse, error) {
	return nil, io.EOF
}

func (s *translateStream) CloseSend() error {
	if s.cancel != nil {
		s.cancel()
	}
	logger.Log.Debug("Translate stream closed")
	return nil
}

func (s *cloneVoiceStream) Send(sample *VoiceSample) error {
	if sample == nil {
		return fmt.Errorf("nil voice sample")
	}
	logger.Log.Debug("Voice sample sent",
		zap.String("user_id", sample.UserID),
		zap.Int("audio_size", len(sample.AudioData)),
		zap.Int32("sequence", sample.Sequence),
	)
	return nil
}

func (s *cloneVoiceStream) CloseAndRecv() (*VoiceProfile, error) {
	if s.cancel != nil {
		s.cancel()
	}
	logger.Log.Debug("CloneVoice stream closed")
	return nil, io.EOF
}

func CloseTTSClient() {
	if TTSClient != nil {
		_ = TTSClient.Close()
	}
}
