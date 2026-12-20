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
	return decodeSession(raw, err, userID, sid)
}

func decodeSession(raw []byte, err error, userID, sid string) (domain.Session, error) {
	if errors.Is(err, goredis.Nil) {
		return domain.Session{}, domain.ErrInvalid
	}
	if err != nil || len(raw) > 4096 {
		return domain.Session{}, domain.ErrUnavailable
	}
	var session domain.Session
	if err := json.Unmarshal(raw, &session); err != nil || session.UserID != userID || session.SID != sid ||
		session.JTI == "" || session.CredentialVersion < 1 || session.SessionEpoch < 1 ||
		session.IssuedAt.IsZero() || session.TokenIssuedAt.IsZero() || session.TokenExpiresAt.IsZero() || session.AbsoluteExpiresAt.IsZero() {
		return domain.Session{}, domain.ErrUnavailable
	}
	return session, nil
}

// rotateSession 比较完整快照再替换；保留剩余 TTL，任何迟到请求都不能复活已删除的键。
const rotateSession = `
local current = redis.call('GET', KEYS[1])
if not current then return false end
if current == ARGV[1] then
  local ttl = redis.call('PTTL', KEYS[1])
  if ttl <= 0 then return false end
  redis.call('SET', KEYS[1], ARGV[2], 'PX', ttl)
  return ARGV[2]
end
return current
`

// Rotate 原子推进会话代际，竞争者取得同一个胜者的快照。
func (s *AdminSessions) Rotate(ctx context.Context, expected, next domain.Session) (domain.Session, error) {
	before, err := json.Marshal(expected)
	if err != nil {
		return domain.Session{}, domain.ErrUnavailable
	}
	after, err := json.Marshal(next)
	if err != nil {
		return domain.Session{}, domain.ErrUnavailable
	}
	raw, err := s.client.Eval(ctx, rotateSession, []string{SessionKey(expected.UserID, expected.SID)}, string(before), string(after)).Text()
	return decodeSession([]byte(raw), err, expected.UserID, expected.SID)
}

// Delete 幂等删除单个会话；不扫描其他用户或其他 sid。
func (s *AdminSessions) Delete(ctx context.Context, userID, sid string) error {
	if err := s.client.Del(ctx, SessionKey(userID, sid)).Err(); err != nil {
		return domain.ErrUnavailable
	}
	return nil
}
