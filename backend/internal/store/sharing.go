package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Preferences are used for every new plan. Empty fields mean no preference.
type Preferences struct {
	HomeCity    string `json:"home_city"`
	Diet        string `json:"diet"`
	Pace        string `json:"pace"`
	BudgetStyle string `json:"budget_style"`
	Needs       string `json:"needs"`
}

const preferencesQuery = `SELECT home_city, diet, pace, budget_style, needs FROM preferences WHERE user_id = $1`

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func preferences(ctx context.Context, q querier, userID string) (p Preferences, err error) {
	err = q.QueryRow(ctx, preferencesQuery, userID).Scan(&p.HomeCity, &p.Diet, &p.Pace, &p.BudgetStyle, &p.Needs)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return
}

func (s *Store) Preferences(ctx context.Context, userID string) (Preferences, error) {
	return preferences(ctx, s.Pool, userID)
}

func (s *Store) SavePreferences(ctx context.Context, userID string, p Preferences) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO preferences (user_id, home_city, diet, pace, budget_style, needs) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (user_id) DO UPDATE SET home_city = EXCLUDED.home_city, diet = EXCLUDED.diet, pace = EXCLUDED.pace,
			budget_style = EXCLUDED.budget_style, needs = EXCLUDED.needs, updated_at = now()`,
		userID, p.HomeCity, p.Diet, p.Pace, p.BudgetStyle, p.Needs)
	return err
}

func (s *Store) DeletePreferences(ctx context.Context, userID string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM preferences WHERE user_id = $1`, userID)
	return err
}

// Share is a link that lets anyone who has it read one plan version.
type Share struct {
	Token   string `json:"token"`
	Version int    `json:"version"`
}

// SharePlan points the trip's link at this version. A trip that has a link keeps it.
func (s *Store) SharePlan(ctx context.Context, userID, planID, newToken string) (sh Share, err error) {
	err = s.Pool.QueryRow(ctx, `
		WITH p AS (
			SELECT p.id, p.trip_id, p.version FROM plan_versions p JOIN trips t ON t.id = p.trip_id WHERE p.id = $1 AND t.user_id = $2
		), saved AS (
			INSERT INTO shares (trip_id, plan_id, token) SELECT trip_id, id, $3 FROM p
			ON CONFLICT (trip_id) DO UPDATE SET plan_id = EXCLUDED.plan_id RETURNING token
		)
		SELECT saved.token, p.version FROM saved, p`, planID, userID, newToken).Scan(&sh.Token, &sh.Version)
	return sh, missing(err)
}

func (s *Store) StopSharing(ctx context.Context, userID, tripID string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM shares s USING trips t WHERE t.id = s.trip_id AND t.id = $1 AND t.user_id = $2`, tripID, userID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// SharedPlan is the only query that does not filter by owner. The token is the permission.
func (s *Store) SharedPlan(ctx context.Context, token string) (p PlanVersion, err error) {
	err = s.Pool.QueryRow(ctx, `
		SELECT p.id, p.version, p.plan, p.created_at FROM shares s JOIN plan_versions p ON p.id = s.plan_id WHERE s.token = $1`, token).
		Scan(&p.ID, &p.Version, &p.Plan, &p.CreatedAt)
	return p, missing(err)
}
