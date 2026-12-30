package db

import (
	"database/sql"
	"time"
)

// GatewayToken is the server-side record of a gateway auth JWT minted by
// POST /api/auth/token (see backend/auth.go). The JWT itself carries this
// row's ID as its "jti" claim — the JWT's signature+expiry authenticate a
// request, this row is what makes revocation, concurrent-connection limits,
// and "registered connections" visibility on the portal possible.
type GatewayToken struct {
	ID           string     `json:"id"`
	Label        string     `json:"label"`
	IssuedAt     time.Time  `json:"issued_at"`
	ExpiresAt    time.Time  `json:"expires_at"`
	Revoked      bool       `json:"revoked"`
	LastUsedAt   *time.Time `json:"last_used_at,omitempty"`
	RequestCount int        `json:"request_count"`
}

// InsertGatewayToken records a newly minted token.
func InsertGatewayToken(t *GatewayToken) error {
	db := GetDB()
	_, err := db.Exec(
		`INSERT INTO gateway_tokens (id, label, issued_at, expires_at, revoked, request_count)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		t.ID, t.Label, t.IssuedAt, t.ExpiresAt, t.Revoked, t.RequestCount,
	)
	return err
}

// GetGatewayToken retrieves a token record by ID (the JWT's jti). Returns
// nil, nil if not found — same "not found isn't an error" convention as
// GetCronJob/GetCronTask in cron.go.
func GetGatewayToken(id string) (*GatewayToken, error) {
	db := GetDB()
	t := &GatewayToken{}
	err := db.QueryRow(
		`SELECT id, label, issued_at, expires_at, revoked, last_used_at, request_count
		 FROM gateway_tokens WHERE id = ?`,
		id,
	).Scan(&t.ID, &t.Label, &t.IssuedAt, &t.ExpiresAt, &t.Revoked, &t.LastUsedAt, &t.RequestCount)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	return t, err
}

// ListGatewayTokens retrieves every token record, most recently issued
// first — powers the portal's "registered connections" view.
func ListGatewayTokens() ([]GatewayToken, error) {
	db := GetDB()
	rows, err := db.Query(
		`SELECT id, label, issued_at, expires_at, revoked, last_used_at, request_count
		 FROM gateway_tokens ORDER BY issued_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tokens []GatewayToken
	for rows.Next() {
		t := GatewayToken{}
		if err := rows.Scan(&t.ID, &t.Label, &t.IssuedAt, &t.ExpiresAt, &t.Revoked, &t.LastUsedAt, &t.RequestCount); err != nil {
			return nil, err
		}
		tokens = append(tokens, t)
	}
	return tokens, rows.Err()
}

// CountActiveGatewayTokens returns how many tokens are neither revoked nor
// expired as of now — what Config.MaxActiveGatewayTokens is checked
// against when minting a new one.
func CountActiveGatewayTokens(now time.Time) (int, error) {
	db := GetDB()
	var count int
	err := db.QueryRow(
		`SELECT COUNT(*) FROM gateway_tokens WHERE revoked = 0 AND expires_at > ?`,
		now,
	).Scan(&count)
	return count, err
}

// RevokeGatewayToken marks a token as revoked; checkGatewayAuth (gateway.go)
// rejects it on the next request regardless of remaining JWT validity.
func RevokeGatewayToken(id string) error {
	db := GetDB()
	_, err := db.Exec(`UPDATE gateway_tokens SET revoked = 1 WHERE id = ?`, id)
	return err
}

// RecordGatewayTokenUse increments the request counter and stamps
// last_used_at — called once per successfully authenticated proxy request.
func RecordGatewayTokenUse(id string, when time.Time) error {
	db := GetDB()
	_, err := db.Exec(
		`UPDATE gateway_tokens SET request_count = request_count + 1, last_used_at = ? WHERE id = ?`,
		when, id,
	)
	return err
}
