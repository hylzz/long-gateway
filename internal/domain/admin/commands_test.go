package admin

import "testing"

func TestManagementInputBounds(t *testing.T) {
	id := "00000000-0000-4000-8000-000000000001"
	falseValue := false
	for _, cmd := range []Command{
		{Operation: ListUsers, Page: 1, PageSize: 101},
		{Operation: ListUsers, Page: 0, PageSize: 20},
		{Operation: GetUser, ID: "not-a-uuid"},
		{Operation: DeleteUser, ID: id},
		{Operation: SetPermissions, ID: id, Version: 1, PermissionIDs: []string{id, id}},
		{Operation: SetPermissions, ID: id, Version: 1},
		{Operation: UpdateUser, ID: id, Version: 1, UserChanges: &UserChanges{MustChangePassword: &falseValue}},
	} {
		if err := cmd.Validate(); err == nil {
			t.Fatalf("invalid input accepted: %s", cmd.Operation)
		}
	}
	if err := (Command{Operation: SetPermissions, ID: id, Version: 1, PermissionIDs: []string{}}).Validate(); err != nil {
		t.Fatal("explicit empty permission set rejected", err)
	}
}
