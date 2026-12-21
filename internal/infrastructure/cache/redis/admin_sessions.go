package redis

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
	goredis "github.com/redis/go-redis/v9"
)

// AdminSessions 将每次登录会话保存在一个 Redis 键中，过期时间固定为会话绝对截止时间；每次认证直接读取 Redis。
type AdminSessions struct {
	client goredis.Cmdable
}

// NewAdminSessions 复用生命周期由应用管理的 Redis 客户端。
func NewAdminSessions(client goredis.Cmdable) *AdminSessions { return &AdminSessions{client: client} }

// SessionKey 以账号 ID 作为 Redis Cluster hash tag，使同一账号的会话键位于同一槽。
func SessionKey(userID, sid string) string { return "lgw:auth:{" + userID + "}:session:" + sid }

// Create 只在键不存在时写入新会话；sid 冲突或 Redis 返回错误时，返回错误，不允许登录流程向客户端返回凭证。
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

// Get 一次读取完整会话；不存在返回 ErrInvalid，Redis 故障或数据损坏返回 ErrUnavailable。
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
	if err := json.Unmarshal(raw, &session); err != nil {
		return domain.Session{}, domain.ErrUnavailable
	}
	if err := session.CheckStoredIdentity(userID, sid); err != nil {
		return domain.Session{}, err
	}
	return session, nil
}

// rotateSession 仅在当前值与预期完整一致时替换会话，并保留剩余过期时间；键不存在时不创建，避免迟到的续签恢复已退出会话。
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

// Rotate 原子更新令牌标识；多个请求同时续签时，只有一个写入，其余取得已更新的同一会话。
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
