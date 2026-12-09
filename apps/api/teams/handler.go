package teams

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"strings"

	"github.com/webdevshayan/entityflow/apps/api/audit"
	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
)

// maxBodyBytes caps every team request body read.
const maxBodyBytes = 1 << 20

// maxNameBytes bounds team names (also CHECK-enforced in SQL).
const maxNameBytes = 100

// handler carries the dependencies shared by the team endpoints.
type handler struct {
	store   Store
	users   auth.UserStore
	auditor audit.Sink
}

// NewHandler mounts the team routes on one subtree handler. The mux is
// wrapped in auth.RequireAuth by NewMux, so every request below carries a
// verified identity.
//
// Permission model (roles: owner > admin > member > viewer):
//   - create team:                 any authenticated non-viewer (creator becomes owner)
//   - read team / member list:     any team member
//   - invite member / change role: team admin or team owner; granting the
//     admin role requires the team owner (or an instance owner)
//   - remove member:               team admin or team owner; removing an
//     admin requires the team owner; the owner row itself is immutable
//   - delete team:                 team owner or instance owner
//
// Instance-level owners/admins bypass the team-role walls so an instance
// owner can always administer their own deployment.
//
// The auditor receives one ledger row per successful mutation (issue #64
// remainder): create/delete team and invite/role-change/remove member.
// Nil skips recording, matching the CRM convention.
func NewHandler(store Store, users auth.UserStore, auditor audit.Sink) http.Handler {
	h := &handler{store: store, users: users, auditor: auditor}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/teams", h.handleCreate)
	mux.HandleFunc("GET /api/teams", h.handleListMine)
	mux.HandleFunc("GET /api/teams/{id}", h.handleGet)
	mux.HandleFunc("DELETE /api/teams/{id}", h.handleDelete)
	mux.HandleFunc("GET /api/teams/{id}/members", h.handleMembers)
	mux.HandleFunc("POST /api/teams/{id}/members", h.handleInvite)
	mux.HandleFunc("PATCH /api/teams/{id}/members/{userID}", h.handleUpdateRole)
	mux.HandleFunc("DELETE /api/teams/{id}/members/{userID}", h.handleRemove)

	return mux
}

// teamRoleOf resolves the caller's standing on a team: their team role, or
// the instance-owner bypass.
func (h *handler) teamRoleOf(r *http.Request, teamID string) (string, bool) {
	id := auth.IdentityFrom(r.Context())
	if id == nil {
		return "", false
	}
	if id.Role == auth.RoleOwner || id.Role == auth.RoleAdmin {
		return auth.RoleOwner, true // instance-level administration
	}

	return h.store.MemberRole(teamID, id.UserID)
}

// handleCreate creates a team; the creator becomes its owner.
func (h *handler) handleCreate(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)

	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil ||
		len(body.Name) == 0 || len(body.Name) > maxNameBytes || strings.TrimSpace(body.Name) == "" {
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "validation_failed"})

		return
	}

	id := auth.IdentityFrom(r.Context())
	team, err := h.store.CreateTeam(Team{Name: body.Name, CreatedBy: id.UserID})
	if err != nil {
		httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "store_error"})

		return
	}

	audit.RecordMutation(h.auditor, r, "team.created", "team", team.ID, nil, team)
	httputil.WriteJSON(w, http.StatusCreated, team)
}

// handleListMine lists the caller's team memberships.
func (h *handler) handleListMine(w http.ResponseWriter, r *http.Request) {
	id := auth.IdentityFrom(r.Context())
	memberships, err := h.store.TeamsForUser(id.UserID)
	if err != nil {
		httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "store_error"})

		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"data": memberships,
		"meta": map[string]int{"total": len(memberships)},
	})
}

// handleGet serves one team to its members; everyone else gets the same
// answer as an unknown team (ids stay non-enumerable).
func (h *handler) handleGet(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("id")
	if _, member := h.teamRoleOf(r, teamID); !member {
		httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})

		return
	}

	team, ok := h.store.TeamByID(teamID)
	if !ok {
		httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})

		return
	}

	id := auth.IdentityFrom(r.Context())
	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"id": team.ID, "name": team.Name, "created_by": team.CreatedBy,
		"created_at": team.CreatedAt, "your_role": h.storeMemberRole(id.UserID, teamID),
	})
}

// storeMemberRole is the raw membership lookup used for display.
func (h *handler) storeMemberRole(userID, teamID string) string {
	role, _ := h.store.MemberRole(teamID, userID)

	return role
}

// handleMembers lists the team's members (any member may read the roster).
func (h *handler) handleMembers(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("id")
	if _, member := h.teamRoleOf(r, teamID); !member {
		httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})

		return
	}

	members, err := h.store.Members(teamID)
	if errors.Is(err, ErrNotFound) {
		httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})

		return
	}
	if err != nil {
		httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "store_error"})

		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"data": members,
		"meta": map[string]int{"total": len(members)},
	})
}

// inviteBody is the invite/role-change payload.
type inviteBody struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

// handleInvite adds a registered user to the team.
func (h *handler) handleInvite(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)

	var body inviteBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil ||
		!auth.ValidRole(body.Role) || body.Role == auth.RoleOwner ||
		len(body.Email) > 320 {
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "validation_failed"})

		return
	}
	if _, err := mail.ParseAddress(body.Email); err != nil {
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "validation_failed"})

		return
	}

	teamID := r.PathValue("id")
	role, member := h.teamRoleOf(r, teamID)
	if !member || !auth.RoleAtLeast(role, auth.RoleAdmin) {
		forbidden(w)

		return
	}
	if body.Role == auth.RoleAdmin && role != auth.RoleOwner {
		// Granting admin is owner-only.
		forbidden(w)

		return
	}

	user, known := h.users.UserByEmail(body.Email)
	if !known {
		httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "user_not_found"})

		return
	}

	if err := h.store.AddMember(teamID, user.ID, body.Role); errors.Is(err, ErrMemberExists) {
		httputil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "member_exists"})

		return
	} else if errors.Is(err, ErrNotFound) {
		httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})

		return
	} else if err != nil {
		httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "store_error"})

		return
	}

	invited := Member{TeamID: teamID, UserID: user.ID, Email: user.Email, Role: body.Role}
	audit.RecordMutation(h.auditor, r, "team.member.invited", "team_member", user.ID, nil, invited)
	httputil.WriteJSON(w, http.StatusCreated, invited)
}

// handleUpdateRole changes one member's team role.
func (h *handler) handleUpdateRole(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)

	var body inviteBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !auth.ValidRole(body.Role) {
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "validation_failed"})

		return
	}

	teamID := r.PathValue("id")
	targetID := r.PathValue("userID")
	role, member := h.teamRoleOf(r, teamID)
	if !member || !auth.RoleAtLeast(role, auth.RoleAdmin) {
		forbidden(w)

		return
	}

	targetRole, known := h.store.MemberRole(teamID, targetID)
	if !known {
		httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})

		return
	}
	if targetRole == auth.RoleOwner || body.Role == auth.RoleOwner {
		// The owner row is immutable; ownership has no API grant path.
		forbidden(w)

		return
	}
	if body.Role == auth.RoleAdmin && role != auth.RoleOwner {
		forbidden(w)

		return
	}

	user, known := h.users.UserByID(targetID)
	email := ""
	if known {
		email = user.Email
	}

	before := Member{TeamID: teamID, UserID: targetID, Email: email, Role: targetRole}
	if err := h.store.UpdateMemberRole(teamID, targetID, body.Role); errors.Is(err, ErrNoMember) {
		httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})

		return
	} else if errors.Is(err, ErrLastOwner) {
		forbidden(w)

		return
	} else if err != nil {
		httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "store_error"})

		return
	}

	after := Member{TeamID: teamID, UserID: targetID, Email: email, Role: body.Role}
	audit.RecordMutation(h.auditor, r, "team.member.role_updated", "team_member", targetID, before, after)
	httputil.WriteJSON(w, http.StatusOK, after)
}

// handleRemove removes one member from the team.
func (h *handler) handleRemove(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("id")
	targetID := r.PathValue("userID")
	role, member := h.teamRoleOf(r, teamID)
	if !member || !auth.RoleAtLeast(role, auth.RoleAdmin) {
		forbidden(w)

		return
	}

	targetRole, known := h.store.MemberRole(teamID, targetID)
	if !known {
		httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})

		return
	}
	if targetRole == auth.RoleOwner {
		forbidden(w)

		return
	}
	if targetRole == auth.RoleAdmin && role != auth.RoleOwner {
		forbidden(w)

		return
	}

	user, known := h.users.UserByID(targetID)
	email := ""
	if known {
		email = user.Email
	}
	before := Member{TeamID: teamID, UserID: targetID, Email: email, Role: targetRole}

	if err := h.store.RemoveMember(teamID, targetID); errors.Is(err, ErrNoMember) {
		httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})

		return
	} else if errors.Is(err, ErrLastOwner) {
		forbidden(w)

		return
	} else if err != nil {
		httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "store_error"})

		return
	}

	audit.RecordMutation(h.auditor, r, "team.member.removed", "team_member", targetID, before, nil)
	w.WriteHeader(http.StatusNoContent)
}

// handleDelete removes the whole team — team owner or instance owner only.
func (h *handler) handleDelete(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("id")
	role, member := h.teamRoleOf(r, teamID)
	if !member || role != auth.RoleOwner {
		forbidden(w)

		return
	}

	before, ok := h.store.TeamByID(teamID)
	if !ok {
		httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})

		return
	}

	if err := h.store.DeleteTeam(teamID); errors.Is(err, ErrNotFound) {
		httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})

		return
	} else if err != nil {
		httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "store_error"})

		return
	}

	audit.RecordMutation(h.auditor, r, "team.deleted", "team", teamID, before, nil)

	w.WriteHeader(http.StatusNoContent)
}

func forbidden(w http.ResponseWriter) {
	httputil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
}
