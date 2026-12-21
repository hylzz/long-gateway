package admin

import (
	"context"

	"github.com/google/uuid"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// UserService 处理管理员账号查询、创建、修改和软删除；创建账号时先在事务外计算密码哈希，再检查权限并保存。
type UserService struct {
	authorization *AuthorizationExecutor
	passwords     domain.Passwords
	passwordSlots chan struct{}
}

// NewUserService 创建账号服务并接收密码实现；authorization 为 nil 时，账号查询和修改均返回不可用错误。
func NewUserService(authorization *AuthorizationExecutor, passwords domain.Passwords) *UserService {
	return &UserService{authorization: authorization, passwords: passwords, passwordSlots: make(chan struct{}, maxConcurrentPasswordChecks)}
}

// ListUsers 分页查询授权范围内的账号。
func (s *UserService) ListUsers(ctx context.Context, actor domain.Identity, query domain.UserQuery) (domain.PageResult[domain.ManagedUser], error) {
	return authorizedResult[domain.PageResult[domain.ManagedUser]](s.authorization.execute(ctx, actor, domain.Command{Operation: domain.ListUsers, Page: query.Page, PageSize: query.PageSize, TenantID: query.TenantID, OrgID: query.OrgID}, s.listUsers))
}

// GetUser 查询范围内单个账号。
func (s *UserService) GetUser(ctx context.Context, actor domain.Identity, id string) (domain.ManagedUser, error) {
	return authorizedResult[domain.ManagedUser](s.authorization.execute(ctx, actor, domain.Command{Operation: domain.GetUser, ID: id}, s.getUser))
}

// CreateUser 创建账号并在授权事务中保存审计。
func (s *UserService) CreateUser(ctx context.Context, actor domain.Identity, input domain.NewUser, requestID string) (domain.ManagedUser, error) {
	// 先校验输入，再在事务外计算密码哈希，避免占用数据库锁。
	if s.authorization == nil {
		return domain.ManagedUser{}, domain.ErrUnavailable
	}
	if err := (domain.Command{Operation: domain.CreateUser, NewUser: &input, RequestID: requestID}).Validate(); err != nil {
		return domain.ManagedUser{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, authorizationTimeout)
	defer cancel()
	select {
	case s.passwordSlots <- struct{}{}:
		defer func() { <-s.passwordSlots }()
	default:
		return domain.ManagedUser{}, domain.ErrBusy
	}
	hash, err := s.passwords.Hash(input.Password)
	if err != nil {
		return domain.ManagedUser{}, domain.ErrUnavailable
	}
	input.PasswordHash, input.Password = hash, ""

	// 输入已在哈希前校验；事务仅接收哈希，不再传递明文密码。
	return authorizedResult[domain.ManagedUser](s.authorization.run(ctx, actor, domain.Command{Operation: domain.CreateUser, NewUser: &input, RequestID: requestID}, s.createUser))
}

// UpdateUser 修改账号；角色、安全状态或首次改密标记改变时，使已有登录会话失效。
func (s *UserService) UpdateUser(ctx context.Context, actor domain.Identity, id string, version int64, patch domain.UserChanges, requestID string) (domain.ManagedUser, error) {
	return authorizedResult[domain.ManagedUser](s.authorization.execute(ctx, actor, domain.Command{Operation: domain.UpdateUser, ID: id, Version: version, UserChanges: &patch, RequestID: requestID}, s.updateUser))
}

// DeleteUser 软删除账号；删除后若没有有效平台账号持有全部 API 权限，则回滚。
func (s *UserService) DeleteUser(ctx context.Context, actor domain.Identity, id string, version int64, requestID string) error {
	_, err := s.authorization.execute(ctx, actor, domain.Command{Operation: domain.DeleteUser, ID: id, Version: version, RequestID: requestID}, s.deleteUser)
	return err
}

func (s *UserService) checkOrg(ctx context.Context, tx *authorizationContext, tenantID, orgID *string) error {
	var tenant string
	if orgID != nil {
		var err error
		tenant, err = tx.store.OrgTenant(ctx, *orgID)
		if err != nil {
			return err
		}
	}
	return tx.authority.CheckOrg(tenantID, orgID, tenant)
}

func (s *UserService) listUsers(ctx context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	if err := tx.authority.CheckUserFilter(c.TenantID); err != nil {
		return operationResult{}, err
	}
	if c.OrgID != nil {
		if err := s.checkOrg(ctx, tx, c.TenantID, c.OrgID); err != nil {
			return operationResult{}, err
		}
	}
	value, err := tx.store.Users(ctx, tx.authority.UserScope(), domain.UserQuery{PageQuery: domain.PageQuery{Page: c.Page, PageSize: c.PageSize}, TenantID: c.TenantID, OrgID: c.OrgID})
	return operationResult{value: value}, err
}

func (s *UserService) createUser(ctx context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	role, err := tx.authority.NewManagedUser(*c.NewUser)
	if err != nil {
		return operationResult{}, err
	}
	if err = s.checkOrg(ctx, tx, c.NewUser.TenantID, c.NewUser.OrgID); err != nil {
		return operationResult{}, err
	}
	id := uuid.NewString()
	if err = tx.store.InsertUser(ctx, id, *c.NewUser, role.Scope); err != nil {
		return operationResult{}, err
	}
	user, err := tx.store.User(ctx, tx.authority.UserScope(), id)
	return operationResult{value: user, id: id, after: user}, err
}

func (s *UserService) mutableUser(ctx context.Context, tx *authorizationContext, c domain.Command) (domain.ManagedUser, error) {
	user, err := tx.store.User(ctx, tx.authority.UserScope(), c.ID)
	if err != nil {
		return user, err
	}
	return user, tx.authority.MutableUser(user, c.Version)
}

func (s *UserService) updateUser(ctx context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	before, err := s.mutableUser(ctx, tx, c)
	if err != nil {
		return operationResult{}, err
	}
	next, invalidate, err := tx.authority.ChangeUser(before, *c.UserChanges)
	if err != nil {
		return operationResult{}, err
	}
	if err = tx.store.UpdateUser(ctx, next, invalidate); err != nil {
		return operationResult{}, err
	}
	after, err := tx.store.User(ctx, tx.authority.UserScope(), c.ID)
	return operationResult{value: after, id: c.ID, before: before, after: after}, err
}

func (s *UserService) deleteUser(ctx context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	before, err := s.mutableUser(ctx, tx, c)
	if err != nil {
		return operationResult{}, err
	}
	if err = tx.store.DeleteUser(ctx, c.ID, c.Version); err != nil {
		return operationResult{}, err
	}
	return operationResult{value: before, id: c.ID, before: before, after: map[string]any{"deleted": true}}, nil
}

func (s *UserService) getUser(ctx context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	value, err := tx.store.User(ctx, tx.authority.UserScope(), c.ID)
	return operationResult{value: value}, err
}
