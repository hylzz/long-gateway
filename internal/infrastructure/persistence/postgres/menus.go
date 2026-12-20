package postgres

import (
	"context"
	"errors"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
	"github.com/jackc/pgx/v5"
)

const menuColumns = `id::text,code,parent_id::text,title,route,sort_order,hidden,version,created_at,updated_at`

func scanMenu(row pgx.Row) (domain.Menu, error) {
	var menu domain.Menu
	err := row.Scan(&menu.ID, &menu.Code, &menu.ParentID, &menu.Title, &menu.Route, &menu.SortOrder, &menu.Hidden, &menu.Version, &menu.CreatedAt, &menu.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return menu, domain.ErrNotFound
	}
	return menu, err
}
func (s *authorizationStore) Menus(ctx context.Context) ([]domain.Menu, error) {
	rows, err := s.tx.Query(ctx, "SELECT "+menuColumns+" FROM auth.menus ORDER BY id LIMIT 257")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	menus := make([]domain.Menu, 0)
	for rows.Next() {
		menu, err := scanMenu(rows)
		if err != nil {
			return nil, err
		}
		menus = append(menus, menu)
	}
	if len(menus) > domain.MaxMenus {
		return nil, domain.ErrUnavailable
	}
	return menus, rows.Err()
}
func (s *authorizationStore) InsertMenu(ctx context.Context, next domain.Menu) (domain.Menu, error) {
	return scanMenu(s.tx.QueryRow(ctx, `INSERT INTO auth.menus(id,code,parent_id,title,route,sort_order,hidden) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING `+menuColumns, next.ID, next.Code, next.ParentID, next.Title, next.Route, next.SortOrder, next.Hidden))
}
func (s *authorizationStore) UpdateMenu(ctx context.Context, next domain.Menu) (domain.Menu, error) {
	if err := changed(s.tx.Exec(ctx, `UPDATE auth.menus SET parent_id=$2,title=$3,route=$4,sort_order=$5,hidden=$6,version=version+1,updated_at=now() WHERE id=$1 AND version=$7`, next.ID, next.ParentID, next.Title, next.Route, next.SortOrder, next.Hidden, next.Version)); err != nil {
		return domain.Menu{}, err
	}
	return scanMenu(s.tx.QueryRow(ctx, "SELECT "+menuColumns+" FROM auth.menus WHERE id=$1", next.ID))
}
func (s *authorizationStore) DeleteMenu(ctx context.Context, id string, version int64) error {
	// 级联删除关联和角色版本推进必须一起提交，避免整组授权覆盖并发删除的结果。
	if _, err := s.tx.Exec(ctx, `UPDATE auth.roles SET version=version+1,updated_at=now() WHERE id IN (SELECT role_id FROM auth.role_menus WHERE menu_id=$1)`, id); err != nil {
		return err
	}
	return changed(s.tx.Exec(ctx, "DELETE FROM auth.menus WHERE id=$1 AND version=$2", id, version))
}
func (s *authorizationStore) MenuGrants(ctx context.Context) ([]domain.MenuGrant, error) {
	rows, err := s.tx.Query(ctx, "SELECT role_id::text,menu_id::text FROM auth.role_menus ORDER BY role_id,menu_id LIMIT 16385")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	grants := make([]domain.MenuGrant, 0)
	for rows.Next() {
		var grant domain.MenuGrant
		if err = rows.Scan(&grant.RoleID, &grant.MenuID); err != nil {
			return nil, err
		}
		grants = append(grants, grant)
	}
	if len(grants) > 16384 {
		return nil, domain.ErrUnavailable
	}
	return grants, rows.Err()
}
func (s *authorizationStore) ReplaceMenus(ctx context.Context, id string, version int64, ids []string) error {
	if err := s.bumpRole(ctx, id, version); err != nil {
		return err
	}
	if _, err := s.tx.Exec(ctx, "DELETE FROM auth.role_menus WHERE role_id=$1", id); err != nil {
		return err
	}
	_, err := s.tx.Exec(ctx, `INSERT INTO auth.role_menus(role_id,menu_id) SELECT $1,unnest($2::uuid[])`, id, ids)
	return err
}
