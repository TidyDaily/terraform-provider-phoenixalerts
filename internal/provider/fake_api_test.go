package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAPI is an in-memory stand-in for the Phoenix Alerts Management API. It replays the
// shapes and rules in docs/api-notes.md, including the measured quirks. It never pages anyone.
type fakeAPI struct {
	mu       sync.Mutex
	seq      int
	teams    map[string]*fTeam
	users    map[string]*fUser
	policies map[string]*fPolicy
	services map[string]*fService
	windows  map[string]*fWindow
	calls    []string // "METHOD path" of every request
	bodies   []map[string]any
	fail     map[string]int // route ("PATCH teams/{}/members/{}") -> 500s left to return
}

type fTeam struct {
	ID, Name, Key string
	Members       []*fMember
	Schedule      *fSchedule
}
type fMember struct {
	UserID, Role string
	InRotation   bool
}
type fSchedule struct {
	Timezone, RotationStartAt string
	Members                   []string
}
type fUser struct {
	ID, JiraAccountID, DisplayName, Email string
	Role, Status                          string
	Timezone                              *string
	Contacts                              []*fContact
}
type fContact struct {
	ID, Type, Value, Status string
	Label                   *string
	Primary, Enabled        bool
}
type fPolicy struct {
	ID, Name, TeamID string
	IsDefault        bool
	Severities       []int64
	RepeatCount      int64
	AutoResolve      *int64
	Steps            []*fStep
}
type fStep struct {
	ID, Type, UserID, TeamID string
	Order, Wait              int64
}
type fService struct {
	ID, Key, Name, TeamID string
	Description           *string
}
type fWindow struct {
	ID, StartsAt, EndsAt string
	Description          *string
	Services             []string
}

const fakeKey = "pm_EXAMPLE"
const fakeStamp = "2026-12-09T16:03:21.200Z"

func newFakeAPI(t *testing.T) (*fakeAPI, string) {
	f := &fakeAPI{
		teams: map[string]*fTeam{}, users: map[string]*fUser{}, policies: map[string]*fPolicy{},
		services: map[string]*fService{}, windows: map[string]*fWindow{}, fail: map[string]int{},
	}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, srv.URL + "/v1"
}

// seedUser adds a user with a verified email contact method.
func (f *fakeAPI) seedUser(jira, name, email string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	u := &fUser{ID: f.id("user"), JiraAccountID: jira, DisplayName: name, Email: email, Role: "MEMBER", Status: "ACTIVE"}
	u.Contacts = []*fContact{{ID: f.id("cm"), Type: "EMAIL", Value: email, Status: "VERIFIED", Primary: true, Enabled: true}}
	f.users[u.ID] = u
	return u.ID
}

func (f *fakeAPI) seedTeam(name, key string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := &fTeam{ID: f.id("team"), Name: name, Key: key}
	f.teams[t.ID] = t
	return t.ID
}

func (f *fakeAPI) called(prefix string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if strings.Contains(c, prefix) {
			return true
		}
	}
	return false
}

func (f *fakeAPI) id(kind string) string {
	f.seq++
	return fmt.Sprintf("%s-%04d", kind, f.seq)
}

type obj = map[string]any

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("x-request-id", "req-fake")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func apiError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, obj{"error": obj{"type": "api_error", "code": code, "message": msg, "request_id": "req-fake", "fields": nil}})
}

// list paginates two items per page so every caller exercises next_cursor.
func list(w http.ResponseWriter, r *http.Request, items []any) {
	start, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
	end := min(start+2, len(items))
	var next any
	if end < len(items) {
		next = strconv.Itoa(end)
	}
	writeJSON(w, http.StatusOK, obj{"object": "list", "data": items[start:end], "next_cursor": next, "has_more": end < len(items)})
}

// normTime re-renders a timestamp the way the API does: UTC with milliseconds (M).
func normTime(s string) (string, bool) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return "", false
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z"), true
}

func str(b obj, k string) string { s, _ := b[k].(string); return s }

func strPtr(b obj, k string) *string {
	if s, ok := b[k].(string); ok {
		return &s
	}
	return nil
}

func i64(v any) int64 { n, _ := v.(float64); return int64(n) }

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	if r.Header.Get("Authorization") != "Bearer "+fakeKey {
		apiError(w, http.StatusUnauthorized, "INVALID_API_KEY", "invalid key")
		return
	}
	var body obj
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	f.bodies = append(f.bodies, body)
	p := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1"), "/"), "/")
	route := r.Method + " " + p[0]
	for i := 1; i < len(p); i++ {
		if i%2 == 1 {
			route += "/{}"
		} else {
			route += "/" + p[i]
		}
	}
	if f.fail[route] > 0 {
		f.fail[route]--
		apiError(w, http.StatusInternalServerError, "INTERNAL", "injected failure")
		return
	}
	switch route {
	case "POST teams":
		f.createTeam(w, body)
	case "GET teams":
		items := []any{}
		for _, t := range f.sortedTeams() {
			items = append(items, f.teamJSON(t, false))
		}
		list(w, r, items)
	case "GET teams/{}", "PATCH teams/{}", "DELETE teams/{}":
		f.team(w, r, p[1], body)
	case "POST teams/{}/members", "PATCH teams/{}/members/{}", "DELETE teams/{}/members/{}":
		f.member(w, r.Method, p, body)
	case "GET teams/{}/schedule", "PUT teams/{}/schedule":
		f.schedule(w, r.Method, p[1], body)
	case "GET users":
		f.listUsers(w, r)
	case "POST users":
		f.createUser(w, body)
	case "GET users/{}", "PATCH users/{}", "DELETE users/{}":
		f.user(w, r.Method, p[1], body)
	case "POST users/{}/contact-methods", "PATCH users/{}/contact-methods/{}", "DELETE users/{}/contact-methods/{}":
		f.contact(w, r.Method, p, body)
	case "POST escalation-policies":
		f.createPolicy(w, body)
	case "GET escalation-policies/{}", "PATCH escalation-policies/{}", "DELETE escalation-policies/{}":
		f.policy(w, r.Method, p[1], body)
	case "POST escalation-policies/{}/steps", "PATCH escalation-policies/{}/steps/{}", "DELETE escalation-policies/{}/steps/{}":
		f.step(w, r.Method, p, body)
	case "POST services", "GET services":
		f.servicesRoot(w, r, body)
	case "GET services/{}", "PATCH services/{}", "DELETE services/{}":
		f.service(w, r.Method, p[1], body)
	case "POST maintenance-windows":
		f.createWindow(w, body)
	case "GET maintenance-windows/{}", "PATCH maintenance-windows/{}", "DELETE maintenance-windows/{}":
		f.window(w, r.Method, p[1], body)
	default:
		// Includes .../verify/start: the provider must never trigger verification.
		apiError(w, http.StatusNotFound, "NOT_FOUND", "no route "+route)
	}
}

// ---- teams ----

func (f *fakeAPI) sortedTeams() []*fTeam {
	out := make([]*fTeam, 0, len(f.teams))
	for _, t := range f.teams {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (f *fakeAPI) teamJSON(t *fTeam, withMembers bool) obj {
	o := obj{"object": "team", "id": t.ID, "name": t.Name, "key": t.Key, "created_at": fakeStamp, "updated_at": fakeStamp}
	if withMembers {
		ms := []any{}
		for _, m := range t.Members {
			ms = append(ms, obj{"user": obj{"id": m.UserID, "display_name": f.users[m.UserID].DisplayName}, "role": m.Role, "in_rotation": m.InRotation})
		}
		o["members"] = ms
	}
	return o
}

func (f *fakeAPI) createTeam(w http.ResponseWriter, b obj) {
	key := str(b, "key")
	if key == "" {
		key = strings.ToLower(strings.ReplaceAll(str(b, "name"), " ", "-"))
	}
	for _, t := range f.teams {
		if t.Key == key {
			writeJSON(w, http.StatusOK, f.teamJSON(t, false)) // existing key: 200, not 201 (D)
			return
		}
	}
	t := &fTeam{ID: f.id("team"), Name: str(b, "name"), Key: key}
	f.teams[t.ID] = t
	// The live API creates a default policy with every team (M, 2026-12-10). Its steps were not
	// captured, so the fake gives it none (U).
	d := &fPolicy{ID: f.id("policy"), Name: t.Name + " Default", TeamID: t.ID, IsDefault: true}
	f.policies[d.ID] = d
	writeJSON(w, http.StatusCreated, f.teamJSON(t, false))
}

// teamPolicies lists a team's policies in ID order.
func (f *fakeAPI) teamPolicies(teamID string) []*fPolicy {
	var out []*fPolicy
	for _, p := range f.policies {
		if p.TeamID == teamID {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// defaultPolicyID returns the ID of the team's default policy, or "" when it has none.
func (f *fakeAPI) defaultPolicyID(teamID string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.teamPolicies(teamID) {
		if p.IsDefault {
			return p.ID
		}
	}
	return ""
}

// seedDefaultPolicyStep adds a step to a policy, as if the team's default policy had one already.
// Each step gets the next step_order: the API forbids duplicates.
func (f *fakeAPI) seedDefaultPolicyStep(policyID, userID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.policies[policyID]
	p.Steps = append(p.Steps, &fStep{ID: f.id("step"), Order: int64(len(p.Steps)) + 1, Wait: 0, Type: "USER", UserID: userID})
}

func (f *fakeAPI) team(w http.ResponseWriter, r *http.Request, id string, b obj) {
	method := r.Method
	t := f.teams[id]
	if t == nil {
		apiError(w, http.StatusNotFound, "NOT_FOUND", "team not found")
		return
	}
	switch method {
	case http.MethodGet:
		o := f.teamJSON(t, true)
		if strings.Contains(r.URL.Query().Get("expand"), "escalation_policies") {
			ps := []any{}
			for _, p := range f.teamPolicies(t.ID) {
				ps = append(ps, f.policyJSON(p, false))
			}
			o["escalation_policies"] = ps
		}
		writeJSON(w, http.StatusOK, o)
	case http.MethodPatch:
		if v, ok := b["name"].(string); ok {
			t.Name = v
		}
		if v, ok := b["key"].(string); ok {
			t.Key = v
		}
		writeJSON(w, http.StatusOK, f.teamJSON(t, false))
	case http.MethodDelete:
		if len(t.Members) > 0 {
			apiError(w, http.StatusConflict, "TEAM_HAS_MEMBERS", "team has members")
			return
		}
		for pid, p := range f.policies {
			if p.TeamID == id {
				delete(f.policies, pid) // U: team delete takes its policies along
			}
		}
		delete(f.teams, id)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (f *fakeAPI) teamTargeted(teamID string) bool {
	for _, p := range f.policies {
		for _, s := range p.Steps {
			if s.TeamID == teamID {
				return true
			}
		}
	}
	return false
}

func (f *fakeAPI) member(w http.ResponseWriter, method string, p []string, b obj) {
	t := f.teams[p[1]]
	if t == nil {
		apiError(w, http.StatusNotFound, "NOT_FOUND", "team not found")
		return
	}
	if method == http.MethodPost {
		uid := str(b, "user_id")
		if f.users[uid] == nil {
			apiError(w, http.StatusNotFound, "NOT_FOUND", "user not found")
			return
		}
		for _, m := range t.Members {
			if m.UserID == uid {
				apiError(w, http.StatusConflict, "ALREADY_MEMBER", "already a member")
				return
			}
		}
		role := str(b, "role")
		if role == "" {
			role = "MEMBER"
		}
		t.Members = append(t.Members, &fMember{UserID: uid, Role: role, InRotation: true})
		writeJSON(w, http.StatusCreated, obj{"user_id": uid, "role": role})
		return
	}
	idx := -1
	for i, m := range t.Members {
		if m.UserID == p[3] {
			idx = i
		}
	}
	if idx < 0 {
		apiError(w, http.StatusNotFound, "NOT_FOUND", "member not found")
		return
	}
	if method == http.MethodPatch {
		if v, ok := b["role"].(string); ok {
			t.Members[idx].Role = v
		}
		if v, ok := b["in_rotation"].(bool); ok {
			t.Members[idx].InRotation = v
		}
		writeJSON(w, http.StatusOK, obj{"user_id": p[3]})
		return
	}
	if len(t.Members) == 1 && f.teamTargeted(t.ID) {
		apiError(w, http.StatusConflict, "LINKED_TARGET_LAST_TEAM_MEMBER", "a policy step targets this team")
		return
	}
	t.Members = append(t.Members[:idx], t.Members[idx+1:]...)
	w.WriteHeader(http.StatusNoContent)
}

func (f *fakeAPI) schedule(w http.ResponseWriter, method, teamID string, b obj) {
	t := f.teams[teamID]
	if t == nil {
		apiError(w, http.StatusNotFound, "NOT_FOUND", "team not found")
		return
	}
	if method == http.MethodPut {
		start, ok := normTime(str(b, "rotation_start_at"))
		if !ok || str(b, "timezone") == "" {
			apiError(w, http.StatusBadRequest, "INVALID_PAYLOAD", "bad schedule")
			return
		}
		s := &fSchedule{Timezone: str(b, "timezone"), RotationStartAt: start, Members: []string{}}
		ms, _ := b["members"].([]any)
		for _, m := range ms {
			u, _ := m.(string)
			s.Members = append(s.Members, u)
		}
		t.Schedule = s
	}
	if t.Schedule == nil {
		apiError(w, http.StatusNotFound, "NOT_FOUND", "no schedule")
		return
	}
	ms := []any{}
	for _, u := range t.Schedule.Members {
		ms = append(ms, obj{"id": u, "display_name": f.users[u].DisplayName})
	}
	writeJSON(w, http.StatusOK, obj{"object": "team_schedule", "id": "sched-" + t.ID, "team": obj{"id": t.ID, "name": t.Name, "key": t.Key},
		"timezone": t.Schedule.Timezone, "rotation_start_at": t.Schedule.RotationStartAt, "members": ms,
		"created_at": fakeStamp, "updated_at": fakeStamp})
}

// ---- users and contact methods ----

func contactJSON(c *fContact) obj {
	return obj{"object": "contact_method", "id": c.ID, "method_type": c.Type, "value": c.Value, "label": c.Label,
		"is_primary": c.Primary, "is_enabled": c.Enabled, "verification_status": c.Status, "created_at": fakeStamp, "updated_at": fakeStamp}
}

func (f *fakeAPI) listUsers(w http.ResponseWriter, r *http.Request) {
	ids := make([]string, 0, len(f.users))
	for id := range f.users {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	items := []any{}
	for _, id := range ids {
		u := f.users[id]
		if j := r.URL.Query().Get("jira_account_id"); j != "" && j != u.JiraAccountID {
			continue
		}
		want := r.URL.Query().Get("status")
		if want == "" {
			want = "ACTIVE" // documented default
		}
		if want != "ALL" && u.Status != want {
			continue
		}
		o := userJSON(u)
		if strings.Contains(r.URL.Query().Get("expand"), "contact_methods") {
			cms := []any{}
			for _, c := range u.Contacts {
				cms = append(cms, contactJSON(c))
			}
			o["contact_methods"] = cms
		} else {
			// Measured live shape (M): a per-type summary, not the documented array.
			o["contact_methods"] = obj{"email": obj{"status": "OPAQUE"}, "phone": obj{"status": "OPAQUE"}}
		}
		items = append(items, o)
	}
	list(w, r, items)
}

func userJSON(u *fUser) obj {
	return obj{"object": "user", "id": u.ID, "jira_account_id": u.JiraAccountID, "display_name": u.DisplayName,
		"email": u.Email, "timezone": u.Timezone, "role": u.Role, "status": u.Status, "teams": []any{},
		"created_at": fakeStamp, "updated_at": fakeStamp}
}

// createUser follows the live API (M, 2026-12-11): 201 for a new user and for reactivating an inactive
// one (same id, fields not sent are kept), 409 for an active one, unverified email contact method seeded.
func (f *fakeAPI) createUser(w http.ResponseWriter, b obj) {
	for _, u := range f.users {
		if u.JiraAccountID != str(b, "jira_account_id") { // matching on email is not measured
			continue
		}
		if u.Status == "ACTIVE" {
			apiError(w, http.StatusConflict, "CONFLICT", "user already exists")
			return
		}
		u.Status, u.DisplayName = "ACTIVE", str(b, "display_name")
		f.patchUser(u, b)
		writeJSON(w, http.StatusCreated, userJSON(u))
		return
	}
	u := &fUser{ID: f.id("user"), JiraAccountID: str(b, "jira_account_id"), DisplayName: str(b, "display_name"),
		Email: str(b, "email"), Role: "MEMBER", Status: "ACTIVE"}
	f.patchUser(u, b)
	u.Contacts = []*fContact{{ID: f.id("cm"), Type: "EMAIL", Value: u.Email, Status: "UNVERIFIED", Primary: true, Enabled: true}}
	f.users[u.ID] = u
	writeJSON(w, http.StatusCreated, userJSON(u))
}

// patchUser applies the fields PATCH honours (M); jira_account_id is accepted and ignored.
func (f *fakeAPI) patchUser(u *fUser, b obj) {
	if v := str(b, "display_name"); v != "" {
		u.DisplayName = v
	}
	if v := str(b, "role"); v != "" {
		u.Role = v
	}
	if _, ok := b["timezone"]; ok {
		u.Timezone = strPtr(b, "timezone")
	}
}

func (f *fakeAPI) user(w http.ResponseWriter, method, id string, b obj) {
	u := f.users[id]
	if u == nil {
		apiError(w, http.StatusNotFound, "NOT_FOUND", "user not found")
		return
	}
	switch method {
	case http.MethodPatch:
		f.patchUser(u, b)
	case http.MethodDelete:
		u.Status = "INACTIVE" // soft delete (M): GET keeps returning the user
	}
	writeJSON(w, http.StatusOK, userJSON(u))
}

func (f *fakeAPI) contact(w http.ResponseWriter, method string, p []string, b obj) {
	u := f.users[p[1]]
	if u == nil {
		apiError(w, http.StatusNotFound, "NOT_FOUND", "user not found")
		return
	}
	if method == http.MethodPost {
		c := &fContact{ID: f.id("cm"), Type: str(b, "method_type"), Value: str(b, "value"), Status: "UNVERIFIED", Label: strPtr(b, "label"), Enabled: true}
		if v, ok := b["is_enabled"].(bool); ok {
			c.Enabled = v
		}
		if v, ok := b["is_primary"].(bool); ok {
			c.Primary = v
		}
		u.Contacts = append(u.Contacts, c)
		writeJSON(w, http.StatusCreated, contactJSON(c))
		return
	}
	idx := -1
	for i, c := range u.Contacts {
		if c.ID == p[3] {
			idx = i
		}
	}
	if idx < 0 {
		apiError(w, http.StatusNotFound, "NOT_FOUND", "contact method not found")
		return
	}
	c := u.Contacts[idx]
	if method == http.MethodPatch {
		if v, ok := b["value"].(string); ok && v != c.Value {
			c.Value, c.Status = v, "UNVERIFIED" // changing value resets verification (D)
		}
		if v, ok := b["label"]; ok {
			c.Label = strPtr(obj{"l": v}, "l")
		}
		if v, ok := b["is_enabled"].(bool); ok {
			c.Enabled = v
		}
		if v, ok := b["is_primary"].(bool); ok {
			c.Primary = v
		}
		writeJSON(w, http.StatusOK, contactJSON(c))
		return
	}
	u.Contacts = append(u.Contacts[:idx], u.Contacts[idx+1:]...)
	w.WriteHeader(http.StatusNoContent)
}

// ---- escalation policies ----

func (f *fakeAPI) reachable(teamID string) bool {
	t := f.teams[teamID]
	if t == nil {
		return false
	}
	for _, m := range t.Members {
		for _, c := range f.users[m.UserID].Contacts {
			if c.Status == "VERIFIED" {
				return true
			}
		}
	}
	return false
}

// checkStep applies the target rules; status 0 means valid.
func (f *fakeAPI) checkStep(s *fStep) (int, string) {
	if s.Wait != 0 && s.Wait < 60 {
		return http.StatusBadRequest, "INVALID_PAYLOAD"
	}
	if s.Type == "USER" {
		if s.UserID == "" || s.TeamID != "" {
			return http.StatusBadRequest, "INVALID_STEP_TARGET"
		}
		return 0, ""
	}
	if s.TeamID == "" || s.UserID != "" {
		return http.StatusBadRequest, "INVALID_STEP_TARGET"
	}
	if !f.reachable(s.TeamID) {
		return http.StatusUnprocessableEntity, "UNREACHABLE_TARGET_TEAM"
	}
	return 0, ""
}

// applyStep merges b into s: an omitted key keeps the stored value, as the live API does (M).
func applyStep(s *fStep, b obj) {
	if v, ok := b["wait_seconds"]; ok {
		s.Wait = i64(v)
	}
	if v, ok := b["target_type"].(string); ok {
		s.Type = v
	}
	if v, ok := b["target_user_id"]; ok {
		s.UserID, _ = v.(string)
	}
	if v, ok := b["target_team_id"]; ok {
		s.TeamID, _ = v.(string)
	}
}

func (f *fakeAPI) policyJSON(p *fPolicy, withSteps bool) obj {
	t := f.teams[p.TeamID]
	var sev any
	if p.Severities != nil {
		sev = p.Severities
	}
	o := obj{"object": "escalation_policy", "id": p.ID, "name": p.Name, "team": obj{"id": t.ID, "name": t.Name, "key": t.Key},
		"is_default": p.IsDefault, "applicable_severities": sev, "repeat_count": p.RepeatCount,
		"auto_resolve_after_hours": p.AutoResolve, "created_at": fakeStamp, "updated_at": fakeStamp}
	if withSteps {
		sort.Slice(p.Steps, func(i, j int) bool { return p.Steps[i].Order < p.Steps[j].Order })
		steps := []any{}
		for _, s := range p.Steps {
			so := obj{"object": "escalation_step", "id": s.ID, "step_order": s.Order, "wait_seconds": s.Wait, "target_type": s.Type, "user": nil, "team": nil}
			if s.UserID != "" {
				so["user"] = obj{"id": s.UserID, "display_name": f.users[s.UserID].DisplayName}
			}
			if s.TeamID != "" {
				tt := f.teams[s.TeamID]
				so["team"] = obj{"id": tt.ID, "name": tt.Name, "key": tt.Key}
			}
			steps = append(steps, so)
		}
		o["steps"] = steps
	}
	return o
}

func applyPolicy(p *fPolicy, b obj) {
	if v, ok := b["policy_name"].(string); ok {
		p.Name = v
	}
	if v, ok := b["is_default"].(bool); ok {
		p.IsDefault = v
	}
	if v, ok := b["repeat_count"]; ok {
		p.RepeatCount = i64(v)
	}
	if v, ok := b["auto_resolve_after_hours"]; ok {
		p.AutoResolve = nil
		if v != nil {
			n := i64(v)
			p.AutoResolve = &n
		}
	}
	if v, ok := b["applicable_severities"]; ok {
		p.Severities = nil
		if arr, ok := v.([]any); ok {
			p.Severities = []int64{}
			for _, x := range arr {
				p.Severities = append(p.Severities, i64(x))
			}
		}
	}
}

func (f *fakeAPI) createPolicy(w http.ResponseWriter, b obj) {
	if f.teams[str(b, "team_uuid")] == nil {
		apiError(w, http.StatusNotFound, "NOT_FOUND", "team not found")
		return
	}
	raw, _ := b["steps"].([]any)
	if len(raw) == 0 {
		apiError(w, http.StatusBadRequest, "INVALID_PAYLOAD", "steps required")
		return
	}
	if v, _ := b["is_default"].(bool); v {
		for _, o := range f.policies {
			if o.TeamID == str(b, "team_uuid") && o.IsDefault {
				// Fails every time, not only under concurrency (M, 2026-12-10).
				apiError(w, http.StatusConflict, "CONCURRENT_DEFAULT_CHANGE", "The team's default escalation policy changed concurrently with this request. Retry.")
				return
			}
		}
	}
	p := &fPolicy{ID: f.id("policy"), TeamID: str(b, "team_uuid")}
	applyPolicy(p, b)
	for _, x := range raw {
		sb, _ := x.(map[string]any)
		s := &fStep{ID: f.id("step"), Order: i64(sb["step_order"])}
		applyStep(s, sb)
		if status, code := f.checkStep(s); status != 0 {
			apiError(w, status, code, "invalid step")
			return
		}
		p.Steps = append(p.Steps, s)
	}
	f.policies[p.ID] = p
	writeJSON(w, http.StatusCreated, f.policyJSON(p, false))
}

func (f *fakeAPI) policy(w http.ResponseWriter, method, id string, b obj) {
	p := f.policies[id]
	if p == nil {
		apiError(w, http.StatusNotFound, "NOT_FOUND", "policy not found")
		return
	}
	switch method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, f.policyJSON(p, true))
	case http.MethodPatch:
		applyPolicy(p, b)
		writeJSON(w, http.StatusOK, f.policyJSON(p, false))
	case http.MethodDelete:
		if p.IsDefault {
			others := 0
			for _, o := range f.policies {
				if o.TeamID == p.TeamID && o.IsDefault && o.ID != p.ID {
					others++
				}
			}
			if others == 0 {
				apiError(w, http.StatusConflict, "LAST_DEFAULT_POLICY_REQUIRED", "a team needs a default policy")
				return
			}
		}
		delete(f.policies, id)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (f *fakeAPI) step(w http.ResponseWriter, method string, p []string, b obj) {
	pol := f.policies[p[1]]
	if pol == nil {
		apiError(w, http.StatusNotFound, "NOT_FOUND", "policy not found")
		return
	}
	if method == http.MethodPost {
		s := &fStep{ID: f.id("step"), Order: i64(b["step_order"])}
		applyStep(s, b)
		for _, o := range pol.Steps {
			if o.Order == s.Order {
				apiError(w, http.StatusConflict, "DUPLICATE_STEP_ORDER", "step_order taken")
				return
			}
		}
		if status, code := f.checkStep(s); status != 0 {
			apiError(w, status, code, "invalid step")
			return
		}
		pol.Steps = append(pol.Steps, s)
		writeJSON(w, http.StatusCreated, obj{"object": "escalation_step", "id": s.ID})
		return
	}
	idx := -1
	for i, s := range pol.Steps {
		if s.ID == p[3] {
			idx = i
		}
	}
	if idx < 0 {
		apiError(w, http.StatusNotFound, "NOT_FOUND", "step not found")
		return
	}
	if method == http.MethodPatch {
		if _, ok := b["step_order"]; ok {
			apiError(w, http.StatusBadRequest, "INVALID_PAYLOAD", "step_order is immutable")
			return
		}
		s := *pol.Steps[idx]
		applyStep(&s, b)
		if status, code := f.checkStep(&s); status != 0 {
			apiError(w, status, code, "invalid step")
			return
		}
		*pol.Steps[idx] = s
		writeJSON(w, http.StatusOK, obj{"object": "escalation_step", "id": s.ID})
		return
	}
	pol.Steps = append(pol.Steps[:idx], pol.Steps[idx+1:]...)
	w.WriteHeader(http.StatusNoContent)
}

// ---- services ----

var policyFieldsOnService = []string{"escalation_policy_uuid", "escalation_policy_id", "policy_uuid", "escalation_policy"}

func (f *fakeAPI) serviceJSON(s *fService) obj {
	t := f.teams[s.TeamID]
	return obj{"object": "service", "id": s.ID, "key": s.Key, "name": s.Name, "team": obj{"id": t.ID, "name": t.Name, "key": t.Key},
		"description": s.Description, "created_at": fakeStamp, "updated_at": fakeStamp, "in_maintenance": false, "active_maintenance_window": nil}
}

func (f *fakeAPI) teamHasPolicy(teamID string) bool {
	for _, p := range f.policies {
		if p.TeamID == teamID && len(p.Steps) > 0 {
			return true
		}
	}
	return false
}

func (f *fakeAPI) servicesRoot(w http.ResponseWriter, r *http.Request, b obj) {
	if r.Method == http.MethodGet {
		ids := make([]string, 0, len(f.services))
		for id := range f.services {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		items := []any{}
		for _, id := range ids {
			items = append(items, f.serviceJSON(f.services[id]))
		}
		list(w, r, items)
		return
	}
	// Policy fields are silently ignored (M); nothing is stored for them.
	teamID := str(b, "team_uuid")
	if f.teams[teamID] == nil {
		apiError(w, http.StatusNotFound, "NOT_FOUND", "team not found")
		return
	}
	if !f.teamHasPolicy(teamID) {
		apiError(w, http.StatusUnprocessableEntity, "TEAM_HAS_NO_POLICY", "team needs an escalation policy with a step")
		return
	}
	key := str(b, "key")
	if key == "" {
		key = strings.ToLower(strings.ReplaceAll(str(b, "name"), " ", "-"))
	}
	s := &fService{ID: f.id("service"), Key: key, Name: str(b, "name"), TeamID: teamID, Description: strPtr(b, "description")}
	f.services[s.ID] = s
	writeJSON(w, http.StatusCreated, f.serviceJSON(s))
}

func (f *fakeAPI) service(w http.ResponseWriter, method, id string, b obj) {
	s := f.services[id]
	if s == nil {
		apiError(w, http.StatusNotFound, "NOT_FOUND", "service not found")
		return
	}
	switch method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, f.serviceJSON(s))
	case http.MethodPatch:
		if v, ok := b["name"].(string); ok {
			s.Name = v
		}
		if v, ok := b["key"].(string); ok {
			s.Key = v
		}
		if v, ok := b["team_uuid"].(string); ok {
			s.TeamID = v
		}
		if v, ok := b["description"]; ok {
			s.Description = strPtr(obj{"d": v}, "d")
		}
		writeJSON(w, http.StatusOK, f.serviceJSON(s))
	case http.MethodDelete:
		delete(f.services, id)
		w.WriteHeader(http.StatusNoContent)
	}
}

// ---- maintenance windows ----

func windowJSON(m *fWindow) obj {
	return obj{"object": "maintenance_window", "id": m.ID, "starts_at": m.StartsAt, "ends_at": m.EndsAt,
		"description": m.Description, "service_uuids": m.Services, "created_at": fakeStamp, "updated_at": fakeStamp}
}

func (f *fakeAPI) applyWindow(w http.ResponseWriter, m *fWindow, b obj) bool {
	if v, ok := b["service_uuids"].([]any); ok {
		m.Services = []string{}
		for _, x := range v {
			id, _ := x.(string)
			if f.services[id] == nil {
				apiError(w, http.StatusNotFound, "NOT_FOUND", "service not found")
				return false
			}
			m.Services = append(m.Services, id)
		}
	}
	for k, dst := range map[string]*string{"starts_at": &m.StartsAt, "ends_at": &m.EndsAt} {
		if v, ok := b[k].(string); ok {
			n, ok := normTime(v)
			if !ok {
				apiError(w, http.StatusBadRequest, "INVALID_PAYLOAD", "bad "+k)
				return false
			}
			*dst = n
		}
	}
	if v, ok := b["description"]; ok {
		m.Description = strPtr(obj{"d": v}, "d")
	}
	if len(m.Services) == 0 || m.EndsAt <= m.StartsAt {
		apiError(w, http.StatusBadRequest, "INVALID_PAYLOAD", "ends_at must be after starts_at")
		return false
	}
	return true
}

func (f *fakeAPI) createWindow(w http.ResponseWriter, b obj) {
	m := &fWindow{ID: f.id("mw")}
	if !f.applyWindow(w, m, b) {
		return
	}
	f.windows[m.ID] = m
	writeJSON(w, http.StatusCreated, windowJSON(m))
}

func (f *fakeAPI) window(w http.ResponseWriter, method, id string, b obj) {
	m := f.windows[id]
	if m == nil {
		apiError(w, http.StatusNotFound, "NOT_FOUND", "window not found")
		return
	}
	switch method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, windowJSON(m))
	case http.MethodPatch:
		c := *m
		if !f.applyWindow(w, &c, b) {
			return
		}
		*m = c
		writeJSON(w, http.StatusOK, windowJSON(m))
	case http.MethodDelete:
		delete(f.windows, id)
		w.WriteHeader(http.StatusNoContent)
	}
}
