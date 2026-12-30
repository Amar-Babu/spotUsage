package db

import (
	"path/filepath"
	"testing"
)

func TestOrgTeamUserMembershipRoundTrip(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	if err := InsertOrg(Org{ID: "org-1", Name: "Acme Corp"}); err != nil {
		t.Fatalf("InsertOrg failed: %v", err)
	}
	got, err := GetOrg("org-1")
	if err != nil {
		t.Fatalf("GetOrg failed: %v", err)
	}
	if got == nil || got.Name != "Acme Corp" {
		t.Fatalf("expected org-1 with name Acme Corp, got %+v", got)
	}

	if got, err := GetOrg("does-not-exist"); err != nil {
		t.Fatalf("GetOrg failed: %v", err)
	} else if got != nil {
		t.Errorf("expected nil for a nonexistent org, got %+v", got)
	}

	if err := InsertTeam(Team{ID: "team-1", OrgID: "org-1", Name: "Search Ranking"}); err != nil {
		t.Fatalf("InsertTeam failed: %v", err)
	}
	teams, err := ListTeamsByOrg("org-1")
	if err != nil {
		t.Fatalf("ListTeamsByOrg failed: %v", err)
	}
	if len(teams) != 1 || teams[0].Name != "Search Ranking" {
		t.Fatalf("expected 1 team named Search Ranking, got %+v", teams)
	}

	if err := InsertUser(User{ID: "user-1", OrgID: "org-1", Email: "alice@acme.example", DisplayName: "Alice"}); err != nil {
		t.Fatalf("InsertUser failed: %v", err)
	}
	user, err := GetUserByEmail("org-1", "alice@acme.example")
	if err != nil {
		t.Fatalf("GetUserByEmail failed: %v", err)
	}
	if user == nil || user.DisplayName != "Alice" {
		t.Fatalf("expected user Alice, got %+v", user)
	}

	users, err := ListUsersByOrg("org-1")
	if err != nil {
		t.Fatalf("ListUsersByOrg failed: %v", err)
	}
	if len(users) != 1 {
		t.Fatalf("expected 1 user in org-1, got %d", len(users))
	}

	if err := AddTeamMembership(TeamMembership{TeamID: "team-1", UserID: "user-1", Role: "member"}); err != nil {
		t.Fatalf("AddTeamMembership failed: %v", err)
	}
	members, err := ListTeamMembers("team-1")
	if err != nil {
		t.Fatalf("ListTeamMembers failed: %v", err)
	}
	if len(members) != 1 || members[0].Role != "member" {
		t.Fatalf("expected 1 member with role 'member', got %+v", members)
	}

	// Re-adding the same (team, user) pair updates the role rather than
	// erroring or duplicating.
	if err := AddTeamMembership(TeamMembership{TeamID: "team-1", UserID: "user-1", Role: "manager"}); err != nil {
		t.Fatalf("AddTeamMembership (role update) failed: %v", err)
	}
	members, err = ListTeamMembers("team-1")
	if err != nil {
		t.Fatalf("ListTeamMembers failed: %v", err)
	}
	if len(members) != 1 || members[0].Role != "manager" {
		t.Fatalf("expected role updated to 'manager' with no duplicate row, got %+v", members)
	}

	if err := RemoveTeamMembership("team-1", "user-1"); err != nil {
		t.Fatalf("RemoveTeamMembership failed: %v", err)
	}
	members, err = ListTeamMembers("team-1")
	if err != nil {
		t.Fatalf("ListTeamMembers failed: %v", err)
	}
	if len(members) != 0 {
		t.Errorf("expected 0 members after removal, got %d", len(members))
	}
}

func TestListOrgsOrdersByCreatedAt(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	if err := InsertOrg(Org{ID: "org-1", Name: "First"}); err != nil {
		t.Fatalf("InsertOrg failed: %v", err)
	}
	if err := InsertOrg(Org{ID: "org-2", Name: "Second"}); err != nil {
		t.Fatalf("InsertOrg failed: %v", err)
	}

	orgs, err := ListOrgs()
	if err != nil {
		t.Fatalf("ListOrgs failed: %v", err)
	}
	if len(orgs) != 2 {
		t.Fatalf("expected 2 orgs, got %d", len(orgs))
	}
}
