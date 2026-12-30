package db

import "time"

// Org, Team, User, TeamMembership are the G-C1 multi-tenancy foundation —
// see schema.sql's comment on why this is schema/DB-layer only for now,
// with no enforcement or API surface yet.

type Org struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

type Team struct {
	ID        string    `json:"id"`
	OrgID     string    `json:"org_id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

type User struct {
	ID          string    `json:"id"`
	OrgID       string    `json:"org_id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	CreatedAt   time.Time `json:"created_at"`
}

type TeamMembership struct {
	TeamID    string    `json:"team_id"`
	UserID    string    `json:"user_id"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

func InsertOrg(o Org) error {
	db := GetDB()
	_, err := db.Exec("INSERT INTO orgs (id, name, created_at) VALUES (?, ?, ?)", o.ID, o.Name, time.Now())
	return err
}

func GetOrg(id string) (*Org, error) {
	db := GetDB()
	var o Org
	err := db.QueryRow("SELECT id, name, created_at FROM orgs WHERE id = ?", id).Scan(&o.ID, &o.Name, &o.CreatedAt)
	if err != nil {
		if err.Error() == "sql: no rows in result set" {
			return nil, nil
		}
		return nil, err
	}
	return &o, nil
}

func ListOrgs() ([]Org, error) {
	db := GetDB()
	rows, err := db.Query("SELECT id, name, created_at FROM orgs ORDER BY created_at ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var orgs []Org
	for rows.Next() {
		var o Org
		if err := rows.Scan(&o.ID, &o.Name, &o.CreatedAt); err != nil {
			return nil, err
		}
		orgs = append(orgs, o)
	}
	return orgs, rows.Err()
}

func InsertTeam(t Team) error {
	db := GetDB()
	_, err := db.Exec("INSERT INTO teams (id, org_id, name, created_at) VALUES (?, ?, ?, ?)", t.ID, t.OrgID, t.Name, time.Now())
	return err
}

func ListTeamsByOrg(orgID string) ([]Team, error) {
	db := GetDB()
	rows, err := db.Query("SELECT id, org_id, name, created_at FROM teams WHERE org_id = ? ORDER BY created_at ASC", orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var teams []Team
	for rows.Next() {
		var t Team
		if err := rows.Scan(&t.ID, &t.OrgID, &t.Name, &t.CreatedAt); err != nil {
			return nil, err
		}
		teams = append(teams, t)
	}
	return teams, rows.Err()
}

func InsertUser(u User) error {
	db := GetDB()
	_, err := db.Exec(
		"INSERT INTO users (id, org_id, email, display_name, created_at) VALUES (?, ?, ?, ?, ?)",
		u.ID, u.OrgID, u.Email, u.DisplayName, time.Now(),
	)
	return err
}

func GetUserByEmail(orgID, email string) (*User, error) {
	db := GetDB()
	var u User
	err := db.QueryRow(
		"SELECT id, org_id, email, display_name, created_at FROM users WHERE org_id = ? AND email = ?",
		orgID, email,
	).Scan(&u.ID, &u.OrgID, &u.Email, &u.DisplayName, &u.CreatedAt)
	if err != nil {
		if err.Error() == "sql: no rows in result set" {
			return nil, nil
		}
		return nil, err
	}
	return &u, nil
}

func ListUsersByOrg(orgID string) ([]User, error) {
	db := GetDB()
	rows, err := db.Query("SELECT id, org_id, email, display_name, created_at FROM users WHERE org_id = ? ORDER BY created_at ASC", orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.OrgID, &u.Email, &u.DisplayName, &u.CreatedAt); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

// AddTeamMembership upserts a user's role on a team — calling this again
// for the same (team, user) pair updates the role rather than erroring,
// matching the "re-add to change role" UX every other membership table in
// this app (e.g. gateway_tokens) uses.
func AddTeamMembership(m TeamMembership) error {
	db := GetDB()
	_, err := db.Exec(
		`INSERT INTO team_memberships (team_id, user_id, role, created_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT(team_id, user_id) DO UPDATE SET role = excluded.role`,
		m.TeamID, m.UserID, m.Role, time.Now(),
	)
	return err
}

func RemoveTeamMembership(teamID, userID string) error {
	db := GetDB()
	_, err := db.Exec("DELETE FROM team_memberships WHERE team_id = ? AND user_id = ?", teamID, userID)
	return err
}

func ListTeamMembers(teamID string) ([]TeamMembership, error) {
	db := GetDB()
	rows, err := db.Query("SELECT team_id, user_id, role, created_at FROM team_memberships WHERE team_id = ? ORDER BY created_at ASC", teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var members []TeamMembership
	for rows.Next() {
		var m TeamMembership
		if err := rows.Scan(&m.TeamID, &m.UserID, &m.Role, &m.CreatedAt); err != nil {
			return nil, err
		}
		members = append(members, m)
	}
	return members, rows.Err()
}
