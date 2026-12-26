package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"
)

type accessGrantView struct {
	ID           int64  `json:"id"`
	UserID       *int64 `json:"user_id"`
	Username     string `json:"username"`
	RoleID       *int64 `json:"role_id"`
	RoleName     string `json:"role_name"`
	AccessRoleID int64  `json:"access_role_id"`
	AccessRole   string `json:"access_role"`
}

type accessUserView struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
}

func (a *API) subjectUsers(r *http.Request) ([]accessUserView, error) {
	users, err := a.access.Users(r.Context())
	if err != nil {
		return nil, err
	}

	items := []accessUserView{}

	for _, user := range users {
		if !user.Disabled && user.RoleID != database.AdminRole {
			items = append(items, accessUserView{ID: user.ID, Username: user.Username, Name: user.Name})
		}
	}

	return items, nil
}

func grantView(id int64, userID *int64, user *database.User, roleID *int64, role *database.Role, accessRole database.Role) accessGrantView {
	view := accessGrantView{ID: id, UserID: userID, RoleID: roleID, AccessRoleID: accessRole.ID, AccessRole: accessRole.Name}
	if user != nil {
		view.Username = user.Username
	}

	if role != nil {
		view.RoleName = role.Name
	}

	return view
}

func serverGrantViews(items []database.ServerAccessGrant) []accessGrantView {
	views := make([]accessGrantView, 0, len(items))
	for _, item := range items {
		views = append(views, grantView(item.ID, item.UserID, item.User, item.RoleID, item.Role, item.AccessRole))
	}

	return views
}

func (a *API) subjectRoles(r *http.Request) ([]service.RoleView, error) {
	roles, err := a.access.Roles(r.Context())
	if err != nil {
		return nil, err
	}

	items := []service.RoleView{}

	for _, role := range roles {
		if role.Scope == model.RoleScopePlatform && role.ID != database.AdminRole {
			items = append(items, role)
		}
	}

	return items, nil
}

func (a *API) sparkAccess(w http.ResponseWriter, r *http.Request) {
	if _, err := a.sparks.Get(r.Context(), r.PathValue("id")); err != nil {
		writeError(w, err)
		return
	}

	items, err := a.access.SparkGrants(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}

	views := make([]accessGrantView, 0, len(items))
	for _, item := range items {
		views = append(views, grantView(item.ID, item.UserID, item.User, item.RoleID, item.Role, item.AccessRole))
	}

	a.writeSparkAccess(w, r, views)
}

func (a *API) sparkAccessOptions(w http.ResponseWriter, r *http.Request) {
	a.writeSparkAccess(w, r, []accessGrantView{})
}

func (a *API) writeSparkAccess(w http.ResponseWriter, r *http.Request, views []accessGrantView) {
	subjects, err := a.subjectRoles(r)
	if err != nil {
		writeError(w, err)
		return
	}

	users, err := a.subjectUsers(r)
	if err != nil {
		writeError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"grants": views, "subject_roles": subjects, "subject_users": users})
}

func (a *API) grantSparkAccess(w http.ResponseWriter, r *http.Request) {
	var input service.AccessGrantInput
	if !decodeRequest(w, r, &input, 8192) {
		return
	}

	auditGrantTarget(r, "spark", input)

	id, err := a.access.GrantSpark(r.Context(), r.PathValue("id"), input)
	if err != nil {
		writeError(w, err)
		return
	}

	w.Header().Set("Campfire-Grant-ID", strconv.FormatInt(id, 10))
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) grantServerAccess(w http.ResponseWriter, r *http.Request) {
	var input service.AccessGrantInput
	if !decodeRequest(w, r, &input, 8192) {
		return
	}

	auditGrantTarget(r, "server", input)

	id, err := a.access.GrantServer(r.Context(), currentUser(r), r.PathValue("id"), input)
	if err != nil {
		writeError(w, err)
		return
	}

	w.Header().Set("Campfire-Grant-ID", strconv.FormatInt(id, 10))
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) updateServerAccess(w http.ResponseWriter, r *http.Request) {
	updateAccessGrant(w, r, a.access.UpdateServerGrant)
}

func (a *API) updateSparkAccess(w http.ResponseWriter, r *http.Request) {
	updateAccessGrant(w, r, a.access.UpdateSparkGrant)
}

func updateAccessGrant(w http.ResponseWriter, r *http.Request, update func(context.Context, string, int64, int64, int64) error) {
	var input struct {
		AccessRoleID int64 `json:"access_role_id"`
	}
	if !decodeRequest(w, r, &input, 8192) {
		return
	}

	writeAccessGrant(w, r, func(ctx context.Context, resource string, id, match int64) error {
		return update(ctx, resource, id, input.AccessRoleID, match)
	})
}

func (a *API) removeServerAccess(w http.ResponseWriter, r *http.Request) {
	writeAccessGrant(w, r, a.access.RemoveServerGrant)
}

func (a *API) removeSparkAccess(w http.ResponseWriter, r *http.Request) {
	writeAccessGrant(w, r, a.access.RemoveSparkGrant)
}

func writeAccessGrant(w http.ResponseWriter, r *http.Request, write func(context.Context, string, int64, int64) error) {
	id, ok := pathNumber(w, r, "grantID")
	if !ok {
		return
	}

	match, ok := numericIfMatch(r)
	if !ok {
		writeError(w, repository.ErrAccessInput)
		return
	}

	if err := write(r.Context(), r.PathValue("id"), id, match); err != nil {
		if match != 0 && errors.Is(err, repository.ErrAccessConflict) {
			writeMessage(w, http.StatusPreconditionFailed, localizedError("access.conflict"), nil)
			return
		}

		writeError(w, err)

		return
	}

	w.WriteHeader(http.StatusNoContent)
}
