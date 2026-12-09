package client

import (
	"encoding/json"
)

// Ref is an embedded {id,name,key} object such as service.team (M, D).
type Ref struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Key  string `json:"key"`
}

type Team struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Key     string       `json:"key"`
	Members []TeamMember `json:"members"` // only on GET /v1/teams/{uuid} (D)
}

// TeamMember entry of GET /v1/teams/{uuid}. Shape is U: the docs only say the
// response includes the member list, so accept user_id, user.id or id.
type TeamMember struct {
	ID         string `json:"id"`
	UserID     string `json:"user_id"`
	User       *Ref   `json:"user"`
	Role       string `json:"role"`
	InRotation *bool  `json:"in_rotation"`
}

func (m TeamMember) UserUUID() string {
	switch {
	case m.UserID != "":
		return m.UserID
	case m.User != nil && m.User.ID != "":
		return m.User.ID
	}
	return m.ID
}

type Schedule struct {
	Timezone        string    `json:"timezone"`
	RotationStartAt string    `json:"rotation_start_at"`
	Members         []UserRef `json:"members"`
}

// UserRef decodes either a bare user UUID string or an object carrying one.
// The members[] element shape of GET .../schedule is U.
type UserRef string

func (u *UserRef) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*u = UserRef(s)
		return nil
	}
	var m TeamMember
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	*u = UserRef(m.UserUUID())
	return nil
}

type User struct {
	ID            string  `json:"id"`
	JiraAccountID string  `json:"jira_account_id"`
	DisplayName   string  `json:"display_name"`
	Email         string  `json:"email"`
	Timezone      *string `json:"timezone"`
	Role          string  `json:"role"`
	Status        string  `json:"status"`
	// contact_methods is left out on purpose: live GET /v1/users returns a summary
	// object {"email":{"status"},"phone":{"status"}} (M), not the documented array.
}

type ContactMethod struct {
	ID                 string  `json:"id"`
	MethodType         string  `json:"method_type"`
	Value              string  `json:"value"`
	Label              *string `json:"label"`
	IsPrimary          bool    `json:"is_primary"`
	IsEnabled          bool    `json:"is_enabled"`
	VerificationStatus string  `json:"verification_status"`
}

type EscalationPolicy struct {
	ID                    string           `json:"id"`
	Name                  string           `json:"name"`
	Team                  Ref              `json:"team"`
	IsDefault             bool             `json:"is_default"`
	ApplicableSeverities  []int64          `json:"applicable_severities"`
	RepeatCount           int64            `json:"repeat_count"`
	AutoResolveAfterHours *int64           `json:"auto_resolve_after_hours"`
	Steps                 []EscalationStep `json:"steps"` // only on GET /{uuid} (D)
}

type EscalationStep struct {
	ID           string `json:"id"`
	StepOrder    int64  `json:"step_order"`
	WaitSeconds  int64  `json:"wait_seconds"`
	TargetType   string `json:"target_type"`
	User         *Ref   `json:"user"`
	Team         *Ref   `json:"team"` // shape not shown in the docs (U); assumed {id,...}
	TargetUserID string `json:"target_user_id"`
	TargetTeamID string `json:"target_team_id"`
}

func (s EscalationStep) UserUUID() string {
	if s.User != nil && s.User.ID != "" {
		return s.User.ID
	}
	return s.TargetUserID
}

func (s EscalationStep) TeamUUID() string {
	if s.Team != nil && s.Team.ID != "" {
		return s.Team.ID
	}
	return s.TargetTeamID
}

type Service struct {
	ID          string  `json:"id"`
	Key         string  `json:"key"`
	Name        string  `json:"name"`
	Team        Ref     `json:"team"`
	Description *string `json:"description"`
}

type MaintenanceWindow struct {
	ID           string   `json:"id"`
	StartsAt     string   `json:"starts_at"`
	EndsAt       string   `json:"ends_at"`
	Description  *string  `json:"description"`
	ServiceUUIDs []string `json:"service_uuids"`
}
