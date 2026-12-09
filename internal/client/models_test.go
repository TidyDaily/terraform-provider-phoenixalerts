package client

import (
	"encoding/json"
	"testing"
)

// Regression: live GET /v1/users returns contact_methods as an object, not an array.
func TestUserIgnoresContactMethodsObject(t *testing.T) {
	var u User
	b := []byte(`{"id":"user-1","email":"carol@example.com","contact_methods":{"email":{"status":"x"},"phone":{"status":"x"}}}`)
	if err := json.Unmarshal(b, &u); err != nil {
		t.Fatalf("decode user: %v", err)
	}
	if u.ID != "user-1" || u.Email != "carol@example.com" {
		t.Fatalf("got %+v", u)
	}
}
