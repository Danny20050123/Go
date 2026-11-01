package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGeneratePokemonIDsReturnsThreeUniqueIDsInRange(t *testing.T) {
	for range 20 {
		ids := generatePokemonIDs()
		seen := make(map[int]bool)

		for _, id := range ids {
			if id < 1 || id > maxPokemonID {
				t.Fatalf("ID %d is outside the valid range", id)
			}
			if seen[id] {
				t.Fatalf("ID %d was generated more than once", id)
			}
			seen[id] = true
		}
	}
}

func TestStartDraftRequiresPlayerID(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/draft", strings.NewReader(`{}`))
	response := httptest.NewRecorder()

	startDraftHandler(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestDraftResponseIncludesPlayerID(t *testing.T) {
	state := draftState{PlayerID: "player-42"}

	if response := state.response(42); response.PlayerID != "player-42" {
		t.Fatalf("player ID = %q, want player-42", response.PlayerID)
	} else if response.GameID != 42 {
		t.Fatalf("game ID = %d, want 42", response.GameID)
	}
}

func TestDraftDatabaseValuesExcludeUnusedTeamSlots(t *testing.T) {
	state := draftState{
		PlayerID: "player-42",
		Picks:    1,
		Choices:  [choicesPerRound]pokemon{{ID: 2}, {ID: 3}, {ID: 4}},
		Team:     [teamSize]pokemon{{ID: 1}},
	}

	choicesJSON, teamJSON, err := state.databaseValues()
	if err != nil {
		t.Fatalf("databaseValues() error = %v", err)
	}
	var choices []pokemon
	if err := json.Unmarshal([]byte(choicesJSON), &choices); err != nil {
		t.Fatalf("decode choices JSON: %v", err)
	}
	if len(choices) != choicesPerRound {
		t.Fatalf("choices count = %d, want %d", len(choices), choicesPerRound)
	}

	var team []pokemon
	if err := json.Unmarshal([]byte(teamJSON), &team); err != nil {
		t.Fatalf("decode team JSON: %v", err)
	}
	if len(team) != 1 || team[0].ID != 1 {
		t.Fatalf("team = %#v, want one picked Pokemon", team)
	}
}

func TestPokemonCacheKeyNormalizesPokemonName(t *testing.T) {
	key := pokemonCacheKey("  Pikachu  ")
	if key != "pokemon:v1:pikachu" {
		t.Fatalf("cache key = %q, want pokemon:v1:pikachu", key)
	}
}

func TestLeaderboardHandlerWithoutDatabase(t *testing.T) {
	previousDatabase := database
	database = nil
	defer func() { database = previousDatabase }()

	request := httptest.NewRequest(http.MethodGet, "/api/leaderboard", nil)
	response := httptest.NewRecorder()

	leaderboardHandler(response, request)

	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusInternalServerError)
	}
}
