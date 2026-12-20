package postgres

import (
	"context"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

func (s *authorizationStore) InsertRole(ctx context.Context, next domain.Role) (domain.Role, error) {
	return scanRole(s.tx.QueryRow(ctx, `INSERT INTO auth.roles (id,code,name,scope,parent_id,delegatable,default_router,is_builtin)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING `+roleColumns, next.ID, next.Code, next.Name, next.Scope, next.ParentID, next.Delegatable, next.DefaultRouter, next.Builtin))
}
func (s *authorizationStore) UpdateRole(ctx context.Context, next domain.Role) (domain.Role, error) {
	if err := changed(s.tx.Exec(ctx, `UPDATE auth.roles SET name=$2,parent_id=$3,delegatable=$4,default_router=$5,version=version+1,updated_at=now()
 WHERE id=$1 AND version=$6`, next.ID, next.Name, next.ParentID, next.Delegatable, next.DefaultRouter, next.Version)); err != nil {
		return domain.Role{}, err
	}
	return scanRole(s.tx.QueryRow(ctx, "SELECT "+roleColumns+" FROM auth.roles WHERE id=$1", next.ID))
}
func (s *authorizationStore) DeleteRole(ctx context.Context, id string, version int64) error {
	return changed(s.tx.Exec(ctx, "DELETE FROM auth.roles WHERE id=$1 AND version=$2", id, version))
}
func (s *authorizationStore) ReplacePermissions(ctx context.Context, id string, version int64, ids []string) error {
	if err := s.bumpRole(ctx, id, version); err != nil {
		return err
	}
	if _, err := s.tx.Exec(ctx, "DELETE FROM auth.role_permissions WHERE role_id=$1", id); err != nil {
		return err
	}
	_, err := s.tx.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT $1,unnest($2::uuid[])`, id, ids)
	return err
}
func (s *authorizationStore) bumpRole(ctx context.Context, id string, version int64) error {
	return changed(s.tx.Exec(ctx, "UPDATE auth.roles SET version=version+1,updated_at=now() WHERE id=$1 AND version=$2", id, version))
}
