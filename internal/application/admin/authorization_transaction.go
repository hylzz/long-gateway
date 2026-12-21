package admin

import (
	"context"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// authorizationContext 保存本次事务读取的账号、权限策略和数据库读写接口；只能在当前事务回调中使用。
type authorizationContext struct {
	store     domain.AuthorizationStore
	authority *domain.Authority
	actor     domain.Account
	build     domain.PolicyBuilder
}

// authorizedAction 是服务传入的具体业务操作；执行器直接调用它，不按 Operation 再次选择执行函数。
type authorizedAction func(context.Context, *authorizationContext, domain.Command) (operationResult, error)

type operationResult struct {
	value  any
	id     string
	before any
	after  any
}

// run 在同一事务中复查身份、检查权限并执行操作；写操作成功后再更新授权版本和审计。
// 调用前必须完成参数校验，并通过 ctx 设置截止时间。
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
		// 部门管理员需要本部门及子部门的完整标识列表，用于限制后续账号查询；其他范围不加载部门树。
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
			// 重新读取变更后的角色和权限，确认仍有可用的完整平台管理员，再更新授权版本并写审计；任一步失败均回滚。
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
