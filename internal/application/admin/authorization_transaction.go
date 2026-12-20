package admin

import (
	"context"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// authorizationContext 只在单次事务回调内存活，保存当前身份、授权快照和存储端口。
type authorizationContext struct {
	store     domain.AuthorizationStore
	authority *domain.Authority
	actor     domain.Account
	build     domain.PolicyBuilder
}

// authorizedAction 由资源服务绑定具体动作；执行器不根据 Operation 分发业务。
type authorizedAction func(context.Context, *authorizationContext, domain.Command) (operationResult, error)

type operationResult struct {
	value  any
	id     string
	before any
	after  any
}

// run 执行已校验的命令；调用方须提供带截止时间的上下文。
func (m *AuthorizationExecutor) run(ctx context.Context, expected domain.Identity, c domain.Command, action authorizedAction) (any, error) {
	var value any
	err := m.transactions.WithinTransaction(ctx, c.Operation.Writes(), func(store domain.AuthorizationStore) error {
		actor, err := store.Account(ctx, expected.ID)
		if err != nil {
			return err
		}
		if err = domain.CheckAuthorizationIdentity(actor, expected); err != nil {
			return err
		}
		data, err := store.PolicyData(ctx)
		if err != nil {
			return err
		}
		authority, err := domain.NewAuthority(actor, data, nil, m.build)
		if err != nil {
			return err
		}
		if err = authority.Allows(c.Operation); err != nil {
			return err
		}
		// 仅需部门范围的请求加载子树；领域层决定范围含义，存储端口只读取结构。
		if actor.Scope == domain.ScopeOrg {
			orgIDs, err := store.OrgSubtree(ctx, *actor.TenantID, *actor.OrgID)
			if err != nil {
				return err
			}
			authority, err = domain.NewAuthority(actor, data, orgIDs, m.build)
			if err != nil {
				return err
			}
		}
		state := authorizationContext{store: store, authority: authority, actor: actor, build: m.build}
		result, err := action(ctx, &state, c)
		if err != nil {
			return err
		}
		if c.Operation.Writes() {
			// 变更后重新读取完整授权事实，在同一事务内验证最后管理员再写版本与审计。
			current, err := state.reloadAuthority(ctx)
			if err != nil {
				return err
			}
			roles, err := store.ActivePlatformRoles(ctx)
			if err != nil {
				return err
			}
			if err = current.CheckPlatformAdministrator(roles); err != nil {
				return err
			}
			if err = store.AdvanceAuthorization(ctx); err != nil {
				return err
			}
			if err = store.AppendAudit(ctx, result.audit(actor.Identity, c)); err != nil {
				return err
			}
		}
		value = result.value
		return nil
	})
	if err != nil {
		return nil, err
	}
	return value, nil
}

func (m *authorizationContext) reloadAuthority(ctx context.Context) (*domain.Authority, error) {
	data, err := m.store.PolicyData(ctx)
	if err != nil {
		return nil, err
	}
	return domain.NewAuthority(m.actor, data, m.authority.UserScope().OrgIDs, m.build)
}

func (r operationResult) audit(actor domain.Identity, c domain.Command) domain.AuditEvent {
	event := domain.AuditEvent{Actor: actor, RequestID: c.RequestID, Action: string(c.Operation), ResourceID: r.id, ResourceType: "role", Before: r.before, After: r.after}
	switch c.Operation {
	case domain.CreateUser, domain.UpdateUser, domain.DeleteUser:
		event.ResourceType = "admin_user"
	case domain.CreateMenu, domain.UpdateMenu, domain.DeleteMenu:
		event.ResourceType = "menu"
	}
	if user, ok := r.value.(domain.ManagedUser); ok {
		event.TenantID, event.OrgID = user.TenantID, user.OrgID
	}
	return event
}

func (m *authorizationContext) loadMenus(ctx context.Context) ([]domain.Menu, error) {
	menus, err := m.store.Menus(ctx)
	if err != nil {
		return nil, err
	}
	if domain.ValidateMenus(menus) != nil {
		return nil, domain.ErrUnavailable
	}
	return menus, nil
}
