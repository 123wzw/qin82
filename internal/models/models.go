package models

import "time"

type User struct {
	ID        int64     `json:"id" db:"id"`
	Username  string    `json:"username" db:"username"`
	Email     string    `json:"email" db:"email"`
	Password  string    `json:"-" db:"password_hash"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

type VoiceSample struct {
	ID        int64     `json:"id" db:"id"`
	UserID    int64     `json:"user_id" db:"user_id"`
	FileName  string    `json:"file_name" db:"file_name"`
	Duration  float64   `json:"duration" db:"duration"`
	SampleRate int32    `json:"sample_rate" db:"sample_rate"`
	Channels  int32     `json:"channels" db:"channels"`
	AudioData []byte    `json:"-" db:"audio_data"`
	ProfileID string    `json:"profile_id,omitempty" db:"profile_id"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
}

type LiveRoom struct {
	ID             string    `json:"id" db:"id"`
	UserID         int64     `json:"user_id" db:"user_id"`
	Title          string    `json:"title" db:"title"`
	SourceLanguage string    `json:"source_language" db:"source_language"`
	TargetLanguage string    `json:"target_language" db:"target_language"`
	Token          string    `json:"token" db:"token"`
	IsActive       bool      `json:"is_active" db:"is_active"`
	CreatedAt      time.Time `json:"created_at" db:"created_at"`
	EndedAt        *time.Time `json:"ended_at,omitempty" db:"ended_at"`
}

type TranslationHistory struct {
	ID            int64     `json:"id" db:"id"`
	RoomID        string    `json:"room_id" db:"room_id"`
	UserID        int64     `json:"user_id" db:"user_id"`
	SourceText    string    `json:"source_text" db:"source_text"`
	TargetText    string    `json:"target_text" db:"target_text"`
	SourceLang    string    `json:"source_lang" db:"source_lang"`
	TargetLang    string    `json:"target_lang" db:"target_lang"`
	AudioData     []byte    `json:"-" db:"audio_data"`
	Timestamp     int64     `json:"timestamp" db:"timestamp"`
	CreatedAt     time.Time `json:"created_at" db:"created_at"`
}

type RegisterRequest struct {
	Username string `json:"username" binding:"required,min=3,max=50"`
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required,min=6"`
}

type LoginRequest struct {
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required"`
}

type AuthResponse struct {
	Token string `json:"token"`
	User  *User  `json:"user"`
}

type CreateRoomRequest struct {
	Title          string `json:"title" binding:"required,max=200"`
	SourceLanguage string `json:"source_language" binding:"required"`
	TargetLanguage string `json:"target_language" binding:"required"`
}

type RoomResponse struct {
	RoomID string `json:"room_id"`
	Token  string `json:"token"`
	Title  string `json:"title"`
}

type Language struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

var SupportedLanguages = []Language{
	{Code: "zh", Name: "Chinese"},
	{Code: "en", Name: "English"},
	{Code: "ja", Name: "Japanese"},
	{Code: "ko", Name: "Korean"},
	{Code: "fr", Name: "French"},
	{Code: "de", Name: "German"},
	{Code: "es", Name: "Spanish"},
}
