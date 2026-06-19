package handlers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
	"voice-clone-gateway/internal/config"
	"voice-clone-gateway/internal/database"
	"voice-clone-gateway/internal/logger"
	"voice-clone-gateway/internal/middleware"
	"voice-clone-gateway/internal/models"
	"voice-clone-gateway/internal/session"
)

type HTTPHandler struct {
	cfg *config.Config
}

func NewHTTPHandler(cfg *config.Config) *HTTPHandler {
	return &HTTPHandler{cfg: cfg}
}

func (h *HTTPHandler) RegisterRoutes(r *gin.Engine) {
	auth := r.Group("/api/auth")
	{
		auth.POST("/register", h.Register)
		auth.POST("/login", h.Login)
	}

	api := r.Group("/api")
	api.Use(middleware.AuthMiddleware(h.cfg))
	{
		voice := api.Group("/voice")
		{
			voice.POST("/upload", h.UploadVoiceSample)
			voice.GET("/samples", h.ListVoiceSamples)
		}

		rooms := api.Group("/rooms")
		rooms.Use(middleware.RateLimitMiddleware(h.cfg))
		{
			rooms.POST("/create", h.CreateRoom)
			rooms.GET("/:id/history", h.GetRoomHistory)
		}
	}

	r.GET("/api/languages", h.GetLanguages)
	r.GET("/api/dialects", h.GetDialects)
	r.GET("/api/emotions", h.GetEmotions)
	r.GET("/health", h.HealthCheck)
}

type DialectInfo struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	NativeName  string `json:"native_name"`
	Description string `json:"description"`
}

type EmotionInfo struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

var SupportedDialects = []DialectInfo{
	{Code: "zh", Name: "Mandarin Chinese", NativeName: "普通话", Description: "Standard Mandarin Chinese"},
	{Code: "zh-yue", Name: "Cantonese", NativeName: "粤语", Description: "Yue Chinese (Guangdong/Hong Kong)"},
	{Code: "zh-sc", Name: "Sichuanese", NativeName: "四川话", Description: "Sichuan Mandarin dialect"},
	{Code: "zh-sh", Name: "Shanghainese", NativeName: "上海话", Description: "Wu Chinese (Shanghai)"},
	{Code: "zh-tw", Name: "Taiwanese Hokkien", NativeName: "闽南语", Description: "Min Nan Chinese (Taiwan)"},
	{Code: "zh-bj", Name: "Beijing Dialect", NativeName: "北京话", Description: "Beijing Mandarin with erhua"},
	{Code: "zh-hak", Name: "Hakka", NativeName: "客家话", Description: "Hakka Chinese dialect"},
	{Code: "zh-tc", Name: "Teochew", NativeName: "潮汕话", Description: "Teo-Swa Min (Chaoshan)"},
}

var SupportedEmotions = []EmotionInfo{
	{Code: "neutral", Name: "Neutral", Description: "Calm, flat, no strong emotion"},
	{Code: "happy", Name: "Happy", Description: "Joyful, positive, high energy"},
	{Code: "sad", Name: "Sad", Description: "Sad, low energy, downcast"},
	{Code: "angry", Name: "Angry", Description: "Angry, aggressive, forceful"},
	{Code: "surprised", Name: "Surprised", Description: "Surprised, startled, amazed"},
	{Code: "fearful", Name: "Fearful", Description: "Scared, anxious, nervous"},
	{Code: "excited", Name: "Excited", Description: "Excited, enthusiastic, passionate"},
	{Code: "calm", Name: "Calm", Description: "Peaceful, relaxed, gentle"},
}

func (h *HTTPHandler) GetDialects(c *gin.Context) {
	if !h.cfg.EnableDialects {
		c.JSON(http.StatusOK, []DialectInfo{SupportedDialects[0]})
		return
	}
	c.JSON(http.StatusOK, SupportedDialects)
}

func (h *HTTPHandler) GetEmotions(c *gin.Context) {
	if !h.cfg.EnableEmotion {
		c.JSON(http.StatusOK, []EmotionInfo{SupportedEmotions[0]})
		return
	}
	c.JSON(http.StatusOK, SupportedEmotions)
}

func (h *HTTPHandler) Register(c *gin.Context) {
	var req models.RegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		logger.Log.Warn("invalid register request", zap.Error(err))
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(h.cfg.RequestTimeout)*time.Second)
	defer cancel()

	var exists bool
	err := database.PostgresPool.QueryRow(ctx,
		"SELECT EXISTS(SELECT 1 FROM users WHERE email = $1)", req.Email,
	).Scan(&exists)
	if err != nil {
		logger.Log.Error("check user exists failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal server error"})
		return
	}
	if exists {
		c.JSON(http.StatusConflict, gin.H{"error": "Email already registered"})
		return
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		logger.Log.Error("hash password failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal server error"})
		return
	}

	var userID int64
	var createdAt, updatedAt time.Time
	err = database.PostgresPool.QueryRow(ctx,
		"INSERT INTO users (username, email, password_hash, created_at, updated_at) VALUES ($1, $2, $3, NOW(), NOW()) RETURNING id, created_at, updated_at",
		req.Username, req.Email, string(hashedPassword),
	).Scan(&userID, &createdAt, &updatedAt)
	if err != nil {
		logger.Log.Error("create user failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal server error"})
		return
	}

	token, err := middleware.GenerateToken(userID, req.Username, req.Email, h.cfg.JWTSecret)
	if err != nil {
		logger.Log.Error("generate token failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal server error"})
		return
	}

	user := &models.User{
		ID:        userID,
		Username:  req.Username,
		Email:     req.Email,
		CreatedAt: createdAt,
		UpdatedAt: updatedAt,
	}

	logger.Log.Info("user registered", zap.Int64("user_id", userID), zap.String("email", req.Email))
	c.JSON(http.StatusCreated, models.AuthResponse{Token: token, User: user})
}

func (h *HTTPHandler) Login(c *gin.Context) {
	var req models.LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		logger.Log.Warn("invalid login request", zap.Error(err))
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(h.cfg.RequestTimeout)*time.Second)
	defer cancel()

	var user models.User
	err := database.PostgresPool.QueryRow(ctx,
		"SELECT id, username, email, password_hash, created_at, updated_at FROM users WHERE email = $1", req.Email,
	).Scan(&user.ID, &user.Username, &user.Email, &user.Password, &user.CreatedAt, &user.UpdatedAt)
	if err == pgx.ErrNoRows {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid credentials"})
		return
	}
	if err != nil {
		logger.Log.Error("query user failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal server error"})
		return
	}

	if err = bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(req.Password)); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid credentials"})
		return
	}

	token, err := middleware.GenerateToken(user.ID, user.Username, user.Email, h.cfg.JWTSecret)
	if err != nil {
		logger.Log.Error("generate token failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal server error"})
		return
	}

	user.Password = ""
	logger.Log.Info("user logged in", zap.Int64("user_id", user.ID))
	c.JSON(http.StatusOK, models.AuthResponse{Token: token, User: &user})
}

func (h *HTTPHandler) UploadVoiceSample(c *gin.Context) {
	userID, _ := c.Get("user_id")
	uid := userID.(int64)

	file, err := c.FormFile("file")
	if err != nil {
		logger.Log.Warn("no file uploaded", zap.Error(err))
		c.JSON(http.StatusBadRequest, gin.H{"error": "No file uploaded"})
		return
	}

	if file.Size > 10*1024*1024 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "File too large, max 10MB"})
		return
	}

	src, err := file.Open()
	if err != nil {
		logger.Log.Error("open file failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to process file"})
		return
	}
	defer src.Close()

	audioData := make([]byte, file.Size)
	if _, err = src.Read(audioData); err != nil {
		logger.Log.Error("read file failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read file"})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(h.cfg.RequestTimeout)*time.Second)
	defer cancel()

	sampleRate, _ := strconv.Atoi(c.DefaultPostForm("sample_rate", "16000"))
	channels, _ := strconv.Atoi(c.DefaultPostForm("channels", "1"))
	duration, _ := strconv.ParseFloat(c.DefaultPostForm("duration", "0"), 64)

	var sampleID int64
	var createdAt time.Time
	err = database.PostgresPool.QueryRow(ctx,
		`INSERT INTO voice_samples (user_id, file_name, duration, sample_rate, channels, audio_data, created_at)
		 VALUES ($1, $2, $3, $4, $5, $6, NOW()) RETURNING id, created_at`,
		uid, file.Filename, duration, sampleRate, channels, audioData,
	).Scan(&sampleID, &createdAt)
	if err != nil {
		logger.Log.Error("save voice sample failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save sample"})
		return
	}

	cacheKey := fmt.Sprintf("voice:sample:%d", sampleID)
	database.RedisClient.Set(ctx, cacheKey, audioData, 24*time.Hour)

	sample := &models.VoiceSample{
		ID:         sampleID,
		UserID:     uid,
		FileName:   file.Filename,
		Duration:   duration,
		SampleRate: int32(sampleRate),
		Channels:   int32(channels),
		CreatedAt:  createdAt,
	}

	logger.Log.Info("voice sample uploaded",
		zap.Int64("sample_id", sampleID),
		zap.Int64("user_id", uid),
		zap.String("file_name", file.Filename),
	)
	c.JSON(http.StatusCreated, sample)
}

func (h *HTTPHandler) ListVoiceSamples(c *gin.Context) {
	userID, _ := c.Get("user_id")
	uid := userID.(int64)

	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(h.cfg.RequestTimeout)*time.Second)
	defer cancel()

	rows, err := database.PostgresPool.Query(ctx,
		`SELECT id, user_id, file_name, duration, sample_rate, channels, profile_id, created_at
		 FROM voice_samples WHERE user_id = $1 ORDER BY created_at DESC LIMIT 100`, uid,
	)
	if err != nil {
		logger.Log.Error("query voice samples failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal server error"})
		return
	}
	defer rows.Close()

	samples := make([]*models.VoiceSample, 0)
	for rows.Next() {
		s := &models.VoiceSample{}
		var profileID *string
		err := rows.Scan(&s.ID, &s.UserID, &s.FileName, &s.Duration, &s.SampleRate, &s.Channels, &profileID, &s.CreatedAt)
		if err != nil {
			logger.Log.Error("scan voice sample failed", zap.Error(err))
			continue
		}
		if profileID != nil {
			s.ProfileID = *profileID
		}
		samples = append(samples, s)
	}

	c.JSON(http.StatusOK, samples)
}

func generateRoomID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (h *HTTPHandler) CreateRoom(c *gin.Context) {
	userID, _ := c.Get("user_id")
	uid := userID.(int64)

	var req models.CreateRoomRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		logger.Log.Warn("invalid create room request", zap.Error(err))
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	validLang := false
	for _, lang := range models.SupportedLanguages {
		if lang.Code == req.SourceLanguage {
			validLang = true
			break
		}
	}
	if !validLang {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid source language"})
		return
	}

	validLang = false
	for _, lang := range models.SupportedLanguages {
		if lang.Code == req.TargetLanguage {
			validLang = true
			break
		}
	}
	if !validLang {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid target language"})
		return
	}

	roomID := generateRoomID()
	token, err := middleware.GenerateRoomToken(roomID, uid, h.cfg.JWTSecret)
	if err != nil {
		logger.Log.Error("generate room token failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal server error"})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(h.cfg.RequestTimeout)*time.Second)
	defer cancel()

	var createdAt time.Time
	err = database.PostgresPool.QueryRow(ctx,
		`INSERT INTO live_rooms (id, user_id, title, source_language, target_language, token, is_active, created_at)
		 VALUES ($1, $2, $3, $4, $5, $6, true, NOW()) RETURNING created_at`,
		roomID, uid, req.Title, req.SourceLanguage, req.TargetLanguage, token,
	).Scan(&createdAt)
	if err != nil {
		logger.Log.Error("create room failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create room"})
		return
	}

	if err = middleware.IncrementRoomCount(h.cfg, roomID); err != nil {
		logger.Log.Warn("failed to increment room count", zap.Error(err))
	}

	session.Manager.CreateRoom(roomID, req.SourceLanguage, req.TargetLanguage)

	logger.Log.Info("room created",
		zap.String("room_id", roomID),
		zap.Int64("user_id", uid),
		zap.String("title", req.Title),
	)

	c.JSON(http.StatusCreated, models.RoomResponse{
		RoomID: roomID,
		Token:  token,
		Title:  req.Title,
	})
}

func (h *HTTPHandler) GetRoomHistory(c *gin.Context) {
	userID, _ := c.Get("user_id")
	uid := userID.(int64)
	roomID := c.Param("id")

	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(h.cfg.RequestTimeout)*time.Second)
	defer cancel()

	var roomUserID int64
	err := database.PostgresPool.QueryRow(ctx,
		"SELECT user_id FROM live_rooms WHERE id = $1", roomID,
	).Scan(&roomUserID)
	if err == pgx.ErrNoRows {
		c.JSON(http.StatusNotFound, gin.H{"error": "Room not found"})
		return
	}
	if err != nil {
		logger.Log.Error("query room failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal server error"})
		return
	}
	if roomUserID != uid {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	rows, err := database.PostgresPool.Query(ctx,
		`SELECT id, room_id, user_id, source_text, target_text, source_lang, target_lang, timestamp, created_at
		 FROM translation_history WHERE room_id = $1 ORDER BY timestamp DESC LIMIT 200`, roomID,
	)
	if err != nil {
		logger.Log.Error("query history failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal server error"})
		return
	}
	defer rows.Close()

	history := make([]*models.TranslationHistory, 0)
	for rows.Next() {
		h := &models.TranslationHistory{}
		err := rows.Scan(&h.ID, &h.RoomID, &h.UserID, &h.SourceText, &h.TargetText,
			&h.SourceLang, &h.TargetLang, &h.Timestamp, &h.CreatedAt)
		if err != nil {
			logger.Log.Error("scan history failed", zap.Error(err))
			continue
		}
		history = append(history, h)
	}

	c.JSON(http.StatusOK, history)
}

func (h *HTTPHandler) GetLanguages(c *gin.Context) {
	c.JSON(http.StatusOK, models.SupportedLanguages)
}

func (h *HTTPHandler) HealthCheck(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(h.cfg.RequestTimeout)*time.Second)
	defer cancel()

	status := gin.H{
		"status":    "ok",
		"timestamp": time.Now().Unix(),
	}

	if err := database.PostgresPool.Ping(ctx); err != nil {
		status["postgres"] = "error"
		status["status"] = "degraded"
	} else {
		status["postgres"] = "ok"
	}

	if err := database.RedisClient.Ping(ctx).Err(); err != nil {
		status["redis"] = "error"
		status["status"] = "degraded"
	} else {
		status["redis"] = "ok"
	}

	count, _ := middleware.GetActiveRoomCount(h.cfg)
	status["active_rooms"] = count

	c.JSON(http.StatusOK, status)
}
