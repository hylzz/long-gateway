package redis

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
	goredis "github.com/redis/go-redis/v9"
)

// AdminSessions 使用带绝对 TTL 的单键存储；不以本地缓存替代 Redis 在线查询。
type AdminSessions struct {
	client goredis.Cmdable
}

// NewAdminSessions 复用生命周期由应用管理的 Redis 客户端。
func NewAdminSessions(client goredis.Cmdable) *AdminSessions { return &AdminSessions{client: client} }

// SessionKey 使用账号 hash tag，使后续续签与撤销可以在同槽执行。
func SessionKey(userID, sid string) string { return "lgw:auth:{" + userID + "}:session:" + sid }

// Create 只创建新 sid，碰撞或不确定结果均不返回可用凭证。
func (s *AdminSessions) Create(ctx context.Context, session domain.Session) error {
	raw, err := json.Marshal(session)
	if err != nil {
		return domain.ErrUnavailable
	}
	ttl := time.Until(session.AbsoluteExpiresAt)
	if ttl <= 0 {
		return domain.ErrUnavailable
	}
	ok, err := s.client.SetNX(ctx, SessionKey(session.UserID, session.SID), raw, ttl).Result()
	if err != nil || !ok {
		return domain.ErrUnavailable
	}
	return nil
}

// Get 单次读取完整会话；缺失返回 401 语义，存储故障或损坏返回 503 语义。
func (s *AdminSessions) Get(ctx context.Context, userID, sid string) (domain.Session, error) {
	raw, err := s.client.Get(ctx, SessionKey(userID, sid)).Bytes()
	if errors.Is(err, goredis.Nil) {
		return domain.Session{}, domain.ErrInvalid
	}
	if err != nil || len(raw) > 4096 {
		return domain.Session{}, domain.ErrUnavailable
	}
	var session domain.Session
	if err := json.Unmarshal(raw, &session); err != nil || session.UserID != userID || session.SID != sid ||
		session.JTI == "" || session.CredentialVersion < 1 || session.SessionEpoch < 1 ||
		session.IssuedAt.IsZero() || session.TokenExpiresAt.IsZero() || session.AbsoluteExpiresAt.IsZero() {
		return domain.Session{}, domain.ErrUnavailable
	}
	return session, nil
}
