package config

import (
	"os"
	"strconv"
)

type Config struct {
	ServerPort         string
	DBHost             string
	DBPort             string
	DBUser             string
	DBPassword         string
	DBName             string
	RedisHost          string
	RedisPort          string
	RedisPassword      string
	RedisDB            int
	RedisPoolSize      int
	RedisMinIdle       int
	JWTSecret          string
	AudioServiceURL    string
	TTSServiceURL      string
	MaxConcurrentRooms int
	LogLevel           string
	WorkerPoolSize     int
	RequestTimeout     int
	EnableDialects     bool
	EnableEmotion      bool
	EnableViseme       bool
}

func Load() *Config {
	return &Config{
		ServerPort:         getEnv("SERVER_PORT", "8080"),
		DBHost:             getEnv("DB_HOST", "localhost"),
		DBPort:             getEnv("DB_PORT", "5432"),
		DBUser:             getEnv("DB_USER", "postgres"),
		DBPassword:         getEnv("DB_PASSWORD", ""),
		DBName:             getEnv("DB_NAME", "voice_clone"),
		RedisHost:          getEnv("REDIS_HOST", "localhost"),
		RedisPort:          getEnv("REDIS_PORT", "6379"),
		RedisPassword:      getEnv("REDIS_PASSWORD", ""),
		RedisDB:            getEnvInt("REDIS_DB", 0),
		RedisPoolSize:      getEnvInt("REDIS_POOL_SIZE", 500),
		RedisMinIdle:       getEnvInt("REDIS_MIN_IDLE", 50),
		JWTSecret:          getEnv("JWT_SECRET", "default-secret-change-in-production"),
		AudioServiceURL:    getEnv("AUDIO_SERVICE_URL", "localhost:50051"),
		TTSServiceURL:      getEnv("TTS_SERVICE_URL", "localhost:50052"),
		MaxConcurrentRooms: getEnvInt("MAX_CONCURRENT_ROOMS", 1000),
		LogLevel:           getEnv("LOG_LEVEL", "info"),
		WorkerPoolSize:     getEnvInt("WORKER_POOL_SIZE", 200),
		RequestTimeout:     getEnvInt("REQUEST_TIMEOUT", 2),
		EnableDialects:     getEnvBool("ENABLE_DIALECTS", true),
		EnableEmotion:      getEnvBool("ENABLE_EMOTION", true),
		EnableViseme:       getEnvBool("ENABLE_VISEME", true),
	}
}

func getEnvBool(key string, defaultValue bool) bool {
	if value, exists := os.LookupEnv(key); exists {
		if boolValue, err := strconv.ParseBool(value); err == nil {
			return boolValue
		}
	}
	return defaultValue
}

func getEnv(key, defaultValue string) string {
	if value, exists := os.LookupEnv(key); exists {
		return value
	}
	return defaultValue
}

func getEnvInt(key string, defaultValue int) int {
	if value, exists := os.LookupEnv(key); exists {
		if intValue, err := strconv.Atoi(value); err == nil {
			return intValue
		}
	}
	return defaultValue
}
