package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultFrontendOrigin = "http://localhost:3000"
	pokeAPIURL            = "https://pokeapi.co/api/v2/pokemon/"
)

// pokeAPIClient has a short timeout so an unavailable upstream API cannot hold
// a draft request open indefinitely.
var pokeAPIClient = &http.Client{Timeout: 5 * time.Second}

var errPokemonNotFound = errors.New("pokemon not found")

// pokemonResponse models only the PokéAPI fields the game needs.
type pokemonResponse struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Types []struct {
		Type struct {
			Name string `json:"name"`
		} `json:"type"`
	} `json:"types"`
	Moves []struct {
		Move struct {
			Name string `json:"name"`
		} `json:"move"`
	} `json:"moves"`
	Stats []struct {
		BaseStat int `json:"base_stat"`
		Stat     struct {
			Name string `json:"name"`
		} `json:"stat"`
	} `json:"stats"`
}

// baseStats holds the six values that make up a Pokémon's draft score.
type baseStats struct {
	HP             int `json:"hp"`
	Attack         int `json:"attack"`
	Defense        int `json:"defense"`
	SpecialAttack  int `json:"special_attack"`
	SpecialDefense int `json:"special_defense"`
	Speed          int `json:"speed"`
}

// pokemon is the game-facing representation stored in drafts and returned to
// the frontend. It deliberately omits PokéAPI fields the game does not use.
type pokemon struct {
	ID    int       `json:"id"`
	Name  string    `json:"name"`
	Types []string  `json:"types"`
	Moves []string  `json:"moves"`
	Stats baseStats `json:"stats"`
	Score int       `json:"score"`
}

// main opens the required backing services, registers API routes, and starts
// the HTTP server.
func main() {
	db, err := openDatabase(context.Background(), os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	database = db
	defer database.Close()
	if err := initializeSchema(context.Background()); err != nil {
		log.Fatal(err)
	}

	pokemonCache = openPokemonCache(context.Background(), os.Getenv("REDIS_URL"))
	if pokemonCache != nil {
		defer pokemonCache.Close()
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", healthHandler)
	mux.HandleFunc("GET /api/pokemon/{name}", pokemonHandler)
	mux.HandleFunc("POST /api/draft", startDraftHandler)
	mux.HandleFunc("GET /api/draft/{gameID}", getDraftHandler)
	mux.HandleFunc("POST /api/draft/{gameID}/picks", pickPokemonHandler)
	mux.HandleFunc("GET /api/leaderboard", leaderboardHandler)

	port := environmentOrDefault("PORT", "8080")
	server := &http.Server{
		Addr:    ":" + port,
		Handler: cors(mux, environmentOrDefault("FRONTEND_ORIGIN", defaultFrontendOrigin)),
	}

	log.Printf("API listening on http://localhost%s", server.Addr)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

// environmentOrDefault keeps local defaults convenient while allowing Docker
// and deployment environments to supply their own configuration.
func environmentOrDefault(name, fallback string) string {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}

	return value
}

// healthHandler gives load balancers and local tooling a lightweight liveness
// check without exposing internal service details.
func healthHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// pokemonHandler returns one Pokémon for the standalone data lookup endpoint.
func pokemonHandler(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if name == "" {
		http.Error(w, "pokemon name is required", http.StatusBadRequest)
		return
	}

	pokemon, err := getPokemon(r.Context(), name)
	if err != nil {
		if errors.Is(err, errPokemonNotFound) {
			http.Error(w, "pokemon not found", http.StatusNotFound)
			return
		}

		log.Printf("get pokemon %q: %v", name, err)
		http.Error(w, "pokemon service unavailable", http.StatusBadGateway)
		return
	}

	writeJSON(w, http.StatusOK, pokemon)
}

// startDraftHandler validates a player ID, generates the opening choices, and
// persists a new game before returning its ID to the frontend.
func startDraftHandler(w http.ResponseWriter, r *http.Request) {
	var request struct {
		PlayerID string `json:"player_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}

	playerID := strings.TrimSpace(request.PlayerID)
	if playerID == "" {
		http.Error(w, errPlayerIDRequired.Error(), http.StatusBadRequest)
		return
	}

	state := draftState{PlayerID: playerID}
	if err := state.generateChoices(r.Context()); err != nil {
		log.Printf("start draft: %v", err)
		http.Error(w, "pokemon service unavailable", http.StatusBadGateway)
		return
	}

	gameID, err := createGame(r.Context(), state)
	if err != nil {
		log.Printf("create game: %v", err)
		http.Error(w, "could not create game", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusCreated, state.response(gameID))
}

// getDraftHandler reloads a persisted game so a player can resume after a page
// refresh or API restart.
func getDraftHandler(w http.ResponseWriter, r *http.Request) {
	gameID, ok := requestGameID(w, r)
	if !ok {
		return
	}

	state, err := getGame(r.Context(), gameID)
	if err != nil {
		if errors.Is(err, errGameNotFound) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		log.Printf("get game %d: %v", gameID, err)
		http.Error(w, "could not load game", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, state.response(gameID))
}

// leaderboardHandler exposes the highest saved score for each player.
func leaderboardHandler(w http.ResponseWriter, r *http.Request) {
	entries, err := getLeaderboard(r.Context())
	if err != nil {
		log.Printf("get leaderboard: %v", err)
		http.Error(w, "leaderboard unavailable", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, entries)
}

// pickPokemonHandler applies one validated choice to a particular persisted
// game. The database layer handles the transaction and concurrent pick safety.
func pickPokemonHandler(w http.ResponseWriter, r *http.Request) {
	var request struct {
		PokemonID int `json:"pokemon_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}

	gameID, ok := requestGameID(w, r)
	if !ok {
		return
	}

	response, err := pickGame(r.Context(), gameID, request.PokemonID)
	if err != nil {
		switch {
		case errors.Is(err, errGameNotFound):
			http.Error(w, err.Error(), http.StatusNotFound)
		case errors.Is(err, errInvalidPick):
			http.Error(w, err.Error(), http.StatusBadRequest)
		case errors.Is(err, errDraftComplete):
			http.Error(w, err.Error(), http.StatusConflict)
		default:
			log.Printf("pick pokemon for game %d: %v", gameID, err)
			http.Error(w, "could not update game", http.StatusInternalServerError)
		}
		return
	}

	writeJSON(w, http.StatusOK, response)
}

// requestGameID parses the path parameter once so all game routes reject the
// same malformed IDs consistently.
func requestGameID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	gameID, err := strconv.ParseInt(r.PathValue("gameID"), 10, 64)
	if err != nil || gameID < 1 {
		http.Error(w, "game ID must be a positive number", http.StatusBadRequest)
		return 0, false
	}

	return gameID, true
}

// getPokemon follows a cache-aside flow: return Redis data first, otherwise
// fetch PokéAPI data and store the successful result for later requests.
func getPokemon(ctx context.Context, name string) (pokemon, error) {
	if cached, found := getCachedPokemon(ctx, name); found {
		return cached, nil
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, pokeAPIURL+url.PathEscape(name), nil)
	if err != nil {
		return pokemon{}, fmt.Errorf("create request: %w", err)
	}

	response, err := pokeAPIClient.Do(request)
	if err != nil {
		return pokemon{}, fmt.Errorf("request pokeapi: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode == http.StatusNotFound {
		return pokemon{}, errPokemonNotFound
	}
	if response.StatusCode != http.StatusOK {
		return pokemon{}, fmt.Errorf("pokeapi returned status %d", response.StatusCode)
	}

	var source pokemonResponse
	if err := json.NewDecoder(response.Body).Decode(&source); err != nil {
		return pokemon{}, fmt.Errorf("decode pokeapi response: %w", err)
	}

	result := pokemon{ID: source.ID, Name: source.Name}
	for _, pokemonType := range source.Types {
		result.Types = append(result.Types, pokemonType.Type.Name)
	}
	for _, move := range source.Moves {
		result.Moves = append(result.Moves, move.Move.Name)
	}
	for _, stat := range source.Stats {
		switch stat.Stat.Name {
		case "hp":
			result.Stats.HP = stat.BaseStat
		case "attack":
			result.Stats.Attack = stat.BaseStat
		case "defense":
			result.Stats.Defense = stat.BaseStat
		case "special-attack":
			result.Stats.SpecialAttack = stat.BaseStat
		case "special-defense":
			result.Stats.SpecialDefense = stat.BaseStat
		case "speed":
			result.Stats.Speed = stat.BaseStat
		}
	}

	result.Score = result.Stats.HP + result.Stats.Attack + result.Stats.Defense +
		result.Stats.SpecialAttack + result.Stats.SpecialDefense + result.Stats.Speed

	cachePokemon(ctx, name, result)
	return result, nil
}

// getPokemonByID keeps random draft selection on the same cached lookup path
// as name-based API requests.
func getPokemonByID(ctx context.Context, id int) (pokemon, error) {
	return getPokemon(ctx, strconv.Itoa(id))
}

// writeJSON is the shared response writer so every successful API response has
// the same content type and encoding behavior.
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("write JSON response: %v", err)
	}
}

// cors permits browser calls only from the configured frontend origin instead
// of allowing every origin to make requests to the API.
func cors(next http.Handler, allowedOrigin string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == allowedOrigin {
			w.Header().Set("Access-Control-Allow-Origin", allowedOrigin)
		}

		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}
