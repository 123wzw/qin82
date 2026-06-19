package session

import (
	"sync"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"
	"voice-clone-gateway/internal/logger"
)

type Client struct {
	ID     string
	Conn   *websocket.Conn
	UserID int64
	Send   chan []byte
	mu     sync.Mutex
}

type RoomSession struct {
	RoomID         string
	SourceLanguage string
	TargetLanguage string
	SourceDialect  string
	Clients        map[string]*Client
	mu             sync.RWMutex
}

type SessionManager struct {
	rooms map[string]*RoomSession
	mu    sync.RWMutex
}

var Manager *SessionManager

func NewSessionManager() *SessionManager {
	return &SessionManager{
		rooms: make(map[string]*RoomSession),
	}
}

func InitManager() {
	Manager = NewSessionManager()
}

func (sm *SessionManager) CreateRoom(roomID, sourceLang, targetLang string) *RoomSession {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	room := &RoomSession{
		RoomID:         roomID,
		SourceLanguage: sourceLang,
		TargetLanguage: targetLang,
		Clients:        make(map[string]*Client),
	}
	sm.rooms[roomID] = room

	logger.Log.Info("room session created",
		zap.String("room_id", roomID),
		zap.String("source_lang", sourceLang),
		zap.String("target_lang", targetLang),
	)
	return room
}

func (sm *SessionManager) GetRoom(roomID string) (*RoomSession, bool) {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	room, exists := sm.rooms[roomID]
	return room, exists
}

func (sm *SessionManager) RemoveRoom(roomID string) {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	if room, exists := sm.rooms[roomID]; exists {
		room.mu.Lock()
		for _, client := range room.Clients {
			close(client.Send)
		}
		room.mu.Unlock()
		delete(sm.rooms, roomID)
		logger.Log.Info("room session removed", zap.String("room_id", roomID))
	}
}

func (sm *SessionManager) AddClient(roomID, clientID string, userID int64, conn *websocket.Conn) *Client {
	sm.mu.Lock()
	room, exists := sm.rooms[roomID]
	if !exists {
		sm.mu.Unlock()
		return nil
	}
	sm.mu.Unlock()

	client := &Client{
		ID:     clientID,
		Conn:   conn,
		UserID: userID,
		Send:   make(chan []byte, 256),
	}

	room.mu.Lock()
	room.Clients[clientID] = client
	room.mu.Unlock()

	logger.Log.Info("client added to room",
		zap.String("room_id", roomID),
		zap.String("client_id", clientID),
		zap.Int64("user_id", userID),
	)
	return client
}

func (sm *SessionManager) RemoveClient(roomID, clientID string) {
	room, exists := sm.GetRoom(roomID)
	if !exists {
		return
	}

	room.mu.Lock()
	if client, ok := room.Clients[clientID]; ok {
		close(client.Send)
		delete(room.Clients, clientID)
		logger.Log.Info("client removed from room",
			zap.String("room_id", roomID),
			zap.String("client_id", clientID),
		)
	}
	room.mu.Unlock()
}

func (rs *RoomSession) SetLanguage(sourceLang, targetLang string) {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	if sourceLang != "" {
		rs.SourceLanguage = sourceLang
	}
	if targetLang != "" {
		rs.TargetLanguage = targetLang
	}
	logger.Log.Info("room language updated",
		zap.String("room_id", rs.RoomID),
		zap.String("source_lang", rs.SourceLanguage),
		zap.String("target_lang", rs.TargetLanguage),
	)
}

func (rs *RoomSession) GetLanguage() (string, string) {
	rs.mu.RLock()
	defer rs.mu.RUnlock()
	return rs.SourceLanguage, rs.TargetLanguage
}

func (rs *RoomSession) SetDialect(dialect string) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	rs.SourceDialect = dialect
	logger.Log.Info("room dialect updated",
		zap.String("room_id", rs.RoomID),
		zap.String("dialect", dialect),
	)
}

func (rs *RoomSession) GetDialect() string {
	rs.mu.RLock()
	defer rs.mu.RUnlock()
	return rs.SourceDialect
}

func (rs *RoomSession) Broadcast(message []byte) {
	rs.mu.RLock()
	clients := make([]*Client, 0, len(rs.Clients))
	for _, client := range rs.Clients {
		clients = append(clients, client)
	}
	rs.mu.RUnlock()

	for _, client := range clients {
		select {
		case client.Send <- message:
		default:
			logger.Log.Warn("client send buffer full, dropping message",
				zap.String("room_id", rs.RoomID),
				zap.String("client_id", client.ID),
			)
		}
	}
}

func (rs *RoomSession) ClientCount() int {
	rs.mu.RLock()
	defer rs.mu.RUnlock()
	return len(rs.Clients)
}

func (c *Client) SendMessage(message []byte) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	select {
	case c.Send <- message:
		return true
	default:
		return false
	}
}
