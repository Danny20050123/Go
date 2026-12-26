package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// database is the shared connection pool opened once when the API starts.
var database *sql.DB

const leaderboardLimit = 10

// leaderboardEntry is the compact public representation of a player's best
// completed score.
type leaderboardEntry struct {
	Rank       int       `json:"rank"`
	PlayerID   string    `json:"player_id"`
	HighScore  int       `json:"high_score"`
	AchievedAt time.Time `json:"achieved_at"`
}

// openDatabase validates the connection at startup so the API does not accept
// requests when PostgreSQL is unreachable.
func openDatabase(ctx context.Context, databaseURL string) (*sql.DB, error) {
	if strings.TrimSpace(databaseURL) == "" {
		return nil, errors.New("DATABASE_URL is required")
	}

	db, err := sql.Open("pgx", databaseURL)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	pingContext, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := db.PingContext(pingContext); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}

	return db, nil
}

// saveHighScore inserts a new player score or replaces an existing score only
// when the new score is higher.
func saveHighScore(ctx context.Context, playerID string, score int) error {
	if database == nil {
		return errors.New("database is not connected")
	}

	return saveHighScoreWith(ctx, database, playerID, score)
}

// sqlExecutor allows the same high-score query to run through either the
// shared pool or a transaction that is completing a game.
type sqlExecutor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// saveHighScoreWith performs the UPSERT using the supplied executor so game
// completion and its high-score update can commit atomically.
func saveHighScoreWith(ctx context.Context, executor sqlExecutor, playerID string, score int) error {
	const query = `
		INSERT INTO high_scores (player_id, high_score)
		VALUES ($1, $2)
		ON CONFLICT (player_id) DO UPDATE
		SET
			high_score = EXCLUDED.high_score,
			achieved_at = CURRENT_TIMESTAMP
		WHERE EXCLUDED.high_score > high_scores.high_score
	`

	if _, err := executor.ExecContext(ctx, query, playerID, score); err != nil {
		return fmt.Errorf("save high score: %w", err)
	}

	return nil
}

// getLeaderboard returns the highest score per player in a deterministic order
// when players share a score.
func getLeaderboard(ctx context.Context) ([]leaderboardEntry, error) {
	if database == nil {
		return nil, errors.New("database is not connected")
	}

	const query = `
		SELECT player_id, high_score, achieved_at
		FROM high_scores
		ORDER BY high_score DESC, achieved_at ASC, player_id ASC
		LIMIT $1
	`

	rows, err := database.QueryContext(ctx, query, leaderboardLimit)
	if err != nil {
		return nil, fmt.Errorf("get leaderboard: %w", err)
	}
	defer rows.Close()

	entries := make([]leaderboardEntry, 0, leaderboardLimit)
	for rows.Next() {
		entry := leaderboardEntry{Rank: len(entries) + 1}
		if err := rows.Scan(&entry.PlayerID, &entry.HighScore, &entry.AchievedAt); err != nil {
			return nil, fmt.Errorf("scan leaderboard row: %w", err)
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read leaderboard rows: %w", err)
	}

	return entries, nil
}
