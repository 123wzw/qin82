package handlers

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"
	"voice-clone-gateway/internal/client"
	"voice-clone-gateway/internal/config"
	"voice-clone-gateway/internal/database"
	"voice-clone-gateway/internal/logger"
	"voice-clone-gateway/internal/middleware"
	"voice-clone-gateway/internal/queue"
	"voice-clone-gateway/internal/session"
)

const (
	writeWait      = 10 * time.Second
	pongWait       = 60 * time.Second
	pingPeriod     = (pongWait * 9) / 10
	maxMessageSize = 1024 * 1024
)

type ControlMessage struct {
	Type        string `json:"type"`
	Target      string `json:"target,omitempty"`
	SourceLang  string `json:"source_lang,omitempty"`
	TargetLang  string `json:"target_lang,omitempty"`
	Dialect     string `json:"dialect,omitempty"`
}

type TranslationMessage struct {
	Type               string                 `json:"type"`
	SourceText         string                 `json:"source_text"`
	TargetText         string                 `json:"target_text"`
	Lang               string                 `json:"lang"`
	Timestamp          int64                  `json:"timestamp"`
	Emotion            string                 `json:"emotion,omitempty"`
	EmotionConfidence  float32                `json:"emotion_confidence,omitempty"`
	Visemes            map[string]interface{} `json:"visemes,omitempty"`
	SourceDialect      string                 `json:"source_dialect,omitempty"`
	MandarinText       string                 `json:"mandarin_text,omitempty"`
	ProcessingTimeMs   float32                `json:"processing_time_ms,omitempty"`
}

type WaveformMessage struct {
	Type    string  `json:"type"`
	Samples []int16 `json:"samples"`
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

type WSHandler struct {
	cfg       *config.Config
	seqCounter int32
}

func NewWSHandler(cfg *config.Config) *WSHandler {
	return &WSHandler{cfg: cfg}
}

func (h *WSHandler) RegisterRoutes(r *gin.Engine) {
	ws := r.Group("/ws")
	ws.Use(middleware.WSAuthMiddleware(h.cfg))
	{
		ws.GET("/stream", h.HandleStream)
	}
}

func (h *WSHandler) HandleStream(c *gin.Context) {
	userID, _ := c.Get("user_id")
	roomID, _ := c.Get("room_id")
	uid := userID.(int64)
	rid := roomID.(string)

	room, exists := session.Manager.GetRoom(rid)
	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "Room not found"})
		return
	}

	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		logger.Log.Error("websocket upgrade failed", zap.Error(err))
		return
	}

	clientID := fmt.Sprintf("%s-%d", rid, time.Now().UnixNano())
	cli := session.Manager.AddClient(rid, clientID, uid, conn)
	if cli == nil {
		conn.Close()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to add client"})
		return
	}

	logger.Log.Info("websocket client connected",
		zap.String("room_id", rid),
		zap.String("client_id", clientID),
		zap.Int64("user_id", uid),
	)

	defer func() {
		session.Manager.RemoveClient(rid, clientID)
		conn.Close()
		logger.Log.Info("websocket client disconnected",
			zap.String("room_id", rid),
			zap.String("client_id", clientID),
		)
		if room.ClientCount() == 0 {
			middleware.DecrementRoomCount(h.cfg, rid)
			session.Manager.RemoveRoom(rid)
			logger.Log.Info("room empty, cleaning up", zap.String("room_id", rid))
		}
	}()

	go h.writePump(cli, room)
	h.readPump(cli, room)
}

func (h *WSHandler) readPump(cli *session.Client, room *session.RoomSession) {
	conn := cli.Conn
	conn.SetReadLimit(maxMessageSize)
	conn.SetReadDeadline(time.Now().Add(pongWait))
	conn.SetPongHandler(func(string) error {
		conn.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})

	for {
		messageType, data, err := conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
				logger.Log.Warn("websocket read error",
					zap.String("client_id", cli.ID),
					zap.Error(err),
				)
			}
			break
		}

		switch messageType {
		case websocket.BinaryMessage:
			h.handleAudioChunk(cli, room, data)
		case websocket.TextMessage:
			h.handleControlMessage(cli, room, data)
		}
	}
}

func (h *WSHandler) writePump(cli *session.Client, room *session.RoomSession) {
	conn := cli.Conn
	ticker := time.NewTicker(pingPeriod)
	defer func() {
		ticker.Stop()
	}()

	for {
		select {
		case message, ok := <-cli.Send:
			conn.SetWriteDeadline(time.Now().Add(writeWait))
			if !ok {
				conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}

			if len(message) > 0 && message[0] == '{' {
				if err := conn.WriteMessage(websocket.TextMessage, message); err != nil {
					logger.Log.Warn("write text message failed", zap.Error(err))
					return
				}
			} else {
				if err := conn.WriteMessage(websocket.BinaryMessage, message); err != nil {
					logger.Log.Warn("write binary message failed", zap.Error(err))
					return
				}
			}

		case <-ticker.C:
			conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func (h *WSHandler) handleAudioChunk(cli *session.Client, room *session.RoomSession, data []byte) {
	seq := atomic.AddInt32(&h.seqCounter, 1)
	sourceLang, targetLang := room.GetLanguage()

	task := &queue.AudioTask{
		RoomID:     room.RoomID,
		UserID:     cli.UserID,
		AudioChunk: data,
		Priority:   0,
		Sequence:   seq,
		Timestamp:  time.Now().Unix(),
	}

	if err := queue.PushTask(task); err != nil {
		logger.Log.Error("push audio task failed",
			zap.String("room_id", room.RoomID),
			zap.Error(err),
		)
	}

	h.sendWaveform(room, data)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if client.TTSClient != nil {
		stream, err := client.TTSClient.TranslateSpeech(ctx)
		if err == nil && stream != nil {
			req := &client.TranslateRequest{
				SessionID:  room.RoomID,
				UserID:     fmt.Sprintf("%d", cli.UserID),
				AudioData:  data,
				SourceLang: sourceLang,
				TargetLang: targetLang,
				IsFinal:    false,
				Sequence:   seq,
			}
			stream.Send(req)
			stream.CloseSend()
		}
	}
}

func (h *WSHandler) handleControlMessage(cli *session.Client, room *session.RoomSession, data []byte) {
	var msg ControlMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		logger.Log.Warn("invalid control message",
			zap.String("client_id", cli.ID),
			zap.Error(err),
		)
		return
	}

	switch msg.Type {
	case "set_language":
		sourceLang, targetLang := room.GetLanguage()
		if msg.SourceLang != "" {
			sourceLang = msg.SourceLang
		}
		if msg.TargetLang != "" {
			targetLang = msg.TargetLang
		} else if msg.Target != "" {
			targetLang = msg.Target
		}
		room.SetLanguage(sourceLang, targetLang)
		logger.Log.Info("language changed",
			zap.String("room_id", room.RoomID),
			zap.String("source", sourceLang),
			zap.String("target", targetLang),
		)
	case "set_source_lang":
		if msg.SourceLang != "" {
			_, targetLang := room.GetLanguage()
			room.SetLanguage(msg.SourceLang, targetLang)
			logger.Log.Info("source language changed",
				zap.String("room_id", room.RoomID),
				zap.String("source", msg.SourceLang),
			)
		}
	case "set_target_lang":
		if msg.TargetLang != "" || msg.Target != "" {
			sourceLang, _ := room.GetLanguage()
			tl := msg.TargetLang
			if tl == "" {
				tl = msg.Target
			}
			room.SetLanguage(sourceLang, tl)
			logger.Log.Info("target language changed",
				zap.String("room_id", room.RoomID),
				zap.String("target", tl),
			)
		}
	case "set_dialect":
		if msg.Dialect != "" {
			room.SetDialect(msg.Dialect)
			logger.Log.Info("dialect changed",
				zap.String("room_id", room.RoomID),
				zap.String("dialect", msg.Dialect),
			)
		}
	default:
		logger.Log.Warn("unknown control message type",
			zap.String("type", msg.Type),
		)
	}
}

func (h *WSHandler) sendWaveform(room *session.RoomSession, audioData []byte) {
	sampleCount := len(audioData) / 2
	if sampleCount > 256 {
		sampleCount = 256
	}

	samples := make([]int16, sampleCount)
	step := len(audioData) / 2 / sampleCount
	if step < 1 {
		step = 1
	}

	for i := 0; i < sampleCount && i*step*2+1 < len(audioData); i++ {
		idx := i * step * 2
		samples[i] = int16(binary.LittleEndian.Uint16(audioData[idx : idx+2]))
	}

	msg := WaveformMessage{
		Type:    "waveform",
		Samples: samples,
	}

	data, err := json.Marshal(msg)
	if err != nil {
		logger.Log.Error("marshal waveform failed", zap.Error(err))
		return
	}

	room.Broadcast(data)
}

type TranslationExtra struct {
	Emotion           string
	EmotionConfidence float32
	VisemesJSON       string
	SourceDialect     string
	MandarinText      string
	SourceLang        string
	ProcessingTime    float32
}

func (h *WSHandler) SendTranslation(roomID, sourceText, targetText, lang string, timestamp int64, extra ...TranslationExtra) {
	room, exists := session.Manager.GetRoom(roomID)
	if !exists {
		return
	}

	msg := TranslationMessage{
		Type:       "translation",
		SourceText: sourceText,
		TargetText: targetText,
		Lang:       lang,
		Timestamp:  timestamp,
	}

	var ex TranslationExtra
	if len(extra) > 0 {
		ex = extra[0]
	}
	if h.cfg.EnableEmotion && ex.Emotion != "" {
		msg.Emotion = ex.Emotion
		msg.EmotionConfidence = ex.EmotionConfidence
	}
	if h.cfg.EnableViseme && ex.VisemesJSON != "" {
		var visemes map[string]interface{}
		if err := json.Unmarshal([]byte(ex.VisemesJSON), &visemes); err == nil {
			msg.Visemes = visemes
		}
	}
	if h.cfg.EnableDialects && ex.SourceDialect != "" {
		msg.SourceDialect = ex.SourceDialect
		if ex.MandarinText != "" {
			msg.MandarinText = ex.MandarinText
		}
	}
	if ex.ProcessingTime > 0 {
		msg.ProcessingTimeMs = ex.ProcessingTime * 1000
	}

	data, err := json.Marshal(msg)
	if err != nil {
		logger.Log.Error("marshal translation failed", zap.Error(err))
		return
	}

	room.Broadcast(data)

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(h.cfg.RequestTimeout)*time.Second)
	defer cancel()

	srcLang := ex.SourceLang
	_, err = database.PostgresPool.Exec(ctx,
		`INSERT INTO translation_history (room_id, source_text, target_text, source_lang, target_lang, timestamp, created_at)
		 VALUES ($1, $2, $3, $4, $5, $6, NOW())`,
		roomID, sourceText, targetText, srcLang, lang, timestamp,
	)
	if err != nil {
		logger.Log.Error("save translation history failed", zap.Error(err))
	}
}

func (h *WSHandler) SendAudio(roomID string, audioData []byte) {
	room, exists := session.Manager.GetRoom(roomID)
	if !exists {
		return
	}
	room.Broadcast(audioData)
}
