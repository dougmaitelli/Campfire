package repository_test

import (
	"fmt"
	"slices"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/permissions"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

func seedMemberGrants(t *testing.T, db *gorm.DB) database.User {
	t.Helper()

	access := repository.NewAccessRepository(db)
	ctx := t.Context()

	member := database.User{Username: "member", RoleID: database.UserRole}

	other := database.User{Username: "other", RoleID: database.CreatorRole}
	for _, record := range []any{&member, &other, &database.Spark{ID: "node", Name: "Node"}, &database.Ember{ID: "game", Name: "Game"}} {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}

	for _, id := range []string{"direct", "inherited", "overlap", "unrelated"} {
		server := database.Server{ID: id, Name: id, SparkID: "node", EmberID: "game"}
		if err := db.Create(&server).Error; err != nil {
			t.Fatal(err)
		}
	}

	newRole := func(name string, extra model.PermissionID) int64 {
		t.Helper()

		role := database.Role{Name: name, Scope: model.RoleScopeServer, Permissions: []database.RolePermission{
			{Permission: permissions.ServerView}, {Permission: extra},
		}}
		if err := access.SaveRole(ctx, &role); err != nil {
			t.Fatal(err)
		}

		return role.ID
	}
	direct := newRole("Power", permissions.ServerOperate)

	inherited := newRole("Console", permissions.ServerConsoleRead)
	for _, grant := range []database.ServerAccessGrant{
		{ServerID: "direct", UserID: &member.ID, AccessRoleID: direct},
		{ServerID: "inherited", RoleID: &member.RoleID, AccessRoleID: inherited},
		{ServerID: "overlap", UserID: &member.ID, AccessRoleID: direct},
		{ServerID: "overlap", RoleID: &member.RoleID, AccessRoleID: inherited},
		{ServerID: "unrelated", UserID: &other.ID, AccessRoleID: direct},
		{ServerID: "unrelated", RoleID: &other.RoleID, AccessRoleID: inherited},
	} {
		if _, err := access.CreateServerGrant(ctx, grant); err != nil {
			t.Fatal(err)
		}
	}

	return member
}

func TestMemberPermissionsParity(t *testing.T) {
	db, auth, _ := authStore(t)
	access := auth.Access()
	ctx := t.Context()
	member := seedMemberGrants(t, db.ORM())

	// Put matching grants on both sides of the 500-ID boundary without
	// inserting hundreds of servers that have no grants.
	ids := []string{"direct", "unrelated"}
	for len(ids) < 499 {
		ids = append(ids, fmt.Sprintf("missing-%d", len(ids)))
	}

	ids = append(ids, "inherited", "overlap")

	var reads int

	if err := db.ORM().Callback().Row().After("gorm:row").Register("count_member_batches", func(*gorm.DB) { reads++ }); err != nil {
		t.Fatal(err)
	}

	check := func(t *testing.T, ids []string, want map[string][]model.PermissionID, batches int) {
		t.Helper()

		reads = 0

		bulk, err := access.MemberPermissions(ctx, member.ID, ids)
		if err != nil {
			t.Fatal(err)
		}

		if reads != batches || len(bulk) != len(want) {
			t.Fatalf("got %d reads and grants %v, want %d reads and grants %v", reads, bulk, batches, want)
		}

		for _, id := range []string{"direct", "inherited", "overlap", "unrelated"} {
			if !slices.Contains(ids, id) {
				continue
			}

			role, err := access.MemberRole(ctx, id, member.ID)
			if err != nil {
				t.Fatal(err)
			}

			var single []model.PermissionID
			for _, p := range role.Permissions {
				single = append(single, p.Permission)
			}

			slices.Sort(single)
			slices.Sort(bulk[id])

			if !slices.Equal(single, want[id]) || !slices.Equal(bulk[id], want[id]) {
				t.Errorf("%s: single %v, batch %v, want %v", id, single, bulk[id], want[id])
			}
		}
	}

	want := map[string][]model.PermissionID{
		"direct":    {permissions.ServerOperate, permissions.ServerView},
		"inherited": {permissions.ServerConsoleRead, permissions.ServerView},
	}

	t.Run("500 IDs", func(t *testing.T) { check(t, ids[:500], want, 1) })

	want["overlap"] = []model.PermissionID{permissions.ServerConsoleRead, permissions.ServerOperate, permissions.ServerView}

	t.Run("501 IDs", func(t *testing.T) { check(t, ids, want, 2) })

	// Leave both grants in place and exercise each inactive predicate alone.
	if err := db.ORM().Model(&member).Update("disabled", true).Error; err != nil {
		t.Fatal(err)
	}

	t.Run("disabled", func(t *testing.T) { check(t, ids, nil, 2) })

	if err := db.ORM().Model(&member).Update("disabled", false).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Delete(&member).Error; err != nil {
		t.Fatal(err)
	}

	t.Run("soft deleted", func(t *testing.T) { check(t, ids, nil, 2) })
}
