package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

var errGameNotFound = errors.New("game not found")

// storedGame mirrors the database row before its JSON fields are converted
// back into the fixed-size in-memory draft representation.
type storedGame struct {
	ID       int64
	PlayerID string
	Picks    int
	Choices  []pokemon
	Team     []pokemon
}

// initializeSchema creates the small set of tables and indexes needed by this
// learning project. A migration tool can replace this startup setup later.
func initializeSchema(ctx context.Context) error {
	if database == nil {
		return errors.New("database is not connected")
	}

	statements := []string{
		`CREATE TABLE IF NOT EXISTS high_scores (
			player_id TEXT PRIMARY KEY CHECK (length(trim(player_id)) > 0),
			high_score INTEGER NOT NULL CHECK (high_score >= 0),
			achieved_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS high_scores_score_desc_idx
			ON high_scores (high_score DESC)`,
		`CREATE TABLE IF NOT EXISTS games (
			id BIGSERIAL PRIMARY KEY,
			player_id TEXT NOT NULL CHECK (length(trim(player_id)) > 0),
			picks INTEGER NOT NULL CHECK (picks >= 0 AND picks <= 6),
			choices JSONB NOT NULL,
			team JSONB NOT NULL,
			completed_at TIMESTAMPTZ,
			created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS games_player_id_idx ON games (player_id)`,
	}

	for _, statement := range statements {
		if _, err := database.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("initialize database schema: %w", err)
		}
	}

	return nil
}

// createGame writes an opening draft and returns the database-generated ID the
// client must include in all later game requests.
func createGame(ctx context.Context, state draftState) (int64, error) {
	if database == nil {
		return 0, errors.New("database is not connected")
	}

	choicesJSON, teamJSON, err := state.databaseValues()
	if err != nil {
		return 0, err
	}

	const query = `
		INSERT INTO games (player_id, picks, choices, team)
		VALUES ($1, $2, $3::jsonb, $4::jsonb)
		RETURNING id
	`

	var gameID int64
	if err := database.QueryRowContext(ctx, query, state.PlayerID, state.Picks, choicesJSON, teamJSON).Scan(&gameID); err != nil {
		return 0, fmt.Errorf("create game: %w", err)
	}

	return gameID, nil
}

// getGame reads a saved draft without locking it because viewing a game never
// changes its state.
func getGame(ctx context.Context, gameID int64) (draftState, error) {
	if database == nil {
		return draftState{}, errors.New("database is not connected")
	}

	const query = `
		SELECT id, player_id, picks, choices, team
		FROM games
		WHERE id = $1
	`

	game, err := scanStoredGame(database.QueryRowContext(ctx, query, gameID))
	if err != nil {
		return draftState{}, err
	}
	return game.state(), nil
}

// pickGame locks one game row, validates and saves a pick, and commits its high
// score in the same transaction if that pick finishes the team.
func pickGame(ctx context.Context, gameID int64, pokemonID int) (draftResponse, error) {
	if database == nil {
		return draftResponse{}, errors.New("database is not connected")
	}

	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return draftResponse{}, fmt.Errorf("begin pick transaction: %w", err)
	}
	defer tx.Rollback()

	// FOR UPDATE prevents two nearly simultaneous picks from both advancing the
	// same draft based on stale choices.
	const query = `
		SELECT id, player_id, picks, choices, team
		FROM games
		WHERE id = $1
		FOR UPDATE
	`
	game, err := scanStoredGame(tx.QueryRowContext(ctx, query, gameID))
	if err != nil {
		return draftResponse{}, err
	}

	nextState := game.state()
	if err := nextState.choose(ctx, pokemonID); err != nil {
		return draftResponse{}, err
	}

	if nextState.Picks == teamSize {
		if err := saveHighScoreWith(ctx, tx, nextState.PlayerID, nextState.response(game.ID).TotalScore); err != nil {
			return draftResponse{}, err
		}
	}

	choicesJSON, teamJSON, err := nextState.databaseValues()
	if err != nil {
		return draftResponse{}, err
	}

	const updateQuery = `
		UPDATE games
		SET
			picks = $2,
			choices = $3::jsonb,
			team = $4::jsonb,
			completed_at = CASE WHEN $5 THEN CURRENT_TIMESTAMP ELSE NULL END,
			updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`
	if _, err := tx.ExecContext(ctx, updateQuery, game.ID, nextState.Picks, choicesJSON, teamJSON, nextState.Picks == teamSize); err != nil {
		return draftResponse{}, fmt.Errorf("update game: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return draftResponse{}, fmt.Errorf("commit pick transaction: %w", err)
	}

	return nextState.response(game.ID), nil
}

// scanStoredGame centralizes row decoding for regular reads and transactional
// locked reads.
func scanStoredGame(row interface{ Scan(...any) error }) (storedGame, error) {
	var game storedGame
	var choicesJSON []byte
	var teamJSON []byte
	if err := row.Scan(&game.ID, &game.PlayerID, &game.Picks, &choicesJSON, &teamJSON); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return storedGame{}, errGameNotFound
		}
		return storedGame{}, fmt.Errorf("read game: %w", err)
	}
	if err := json.Unmarshal(choicesJSON, &game.Choices); err != nil {
		return storedGame{}, fmt.Errorf("decode game choices: %w", err)
	}
	if err := json.Unmarshal(teamJSON, &game.Team); err != nil {
		return storedGame{}, fmt.Errorf("decode game team: %w", err)
	}

	return game, nil
}

// state converts JSON-friendly database slices back into the fixed-size arrays
// used by the game rules.
func (game storedGame) state() draftState {
	state := draftState{PlayerID: game.PlayerID, Picks: game.Picks}
	copy(state.Choices[:], game.Choices)
	copy(state.Team[:], game.Team)
	return state
}

// databaseValues avoids persisting unused array slots, while preserving the
// current choices needed to resume an incomplete draft exactly.
func (draft draftState) databaseValues() (string, string, error) {
	team := make([]pokemon, draft.Picks)
	copy(team, draft.Team[:draft.Picks])

	choices := make([]pokemon, 0, choicesPerRound)
	if draft.Picks < teamSize {
		choices = append(choices, draft.Choices[:]...)
	}

	choicesJSON, err := json.Marshal(choices)
	if err != nil {
		return "", "", fmt.Errorf("encode game choices: %w", err)
	}
	teamJSON, err := json.Marshal(team)
	if err != nil {
		return "", "", fmt.Errorf("encode game team: %w", err)
	}

	return string(choicesJSON), string(teamJSON), nil
}
