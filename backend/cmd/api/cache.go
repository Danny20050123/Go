package main

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// Pokémon metadata changes rarely, so a one-day cache avoids repeated external
// requests while still allowing eventual refreshes.
const pokemonCacheTTL = 24 * time.Hour

var pokemonCache *redis.Client

// openPokemonCache treats Redis as an optional performance dependency. The
// game can still work from PokéAPI when Redis is not configured or unavailable.
func openPokemonCache(ctx context.Context, redisURL string) *redis.Client {
	if strings.TrimSpace(redisURL) == "" {
		log.Print("Redis cache disabled: REDIS_URL is not set")
		return nil
	}

	options, err := redis.ParseURL(redisURL)
	if err != nil {
		log.Printf("Redis cache disabled: invalid REDIS_URL: %v", err)
		return nil
	}

	client := redis.NewClient(options)
	pingContext, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := client.Ping(pingContext).Err(); err != nil {
		log.Printf("Redis cache disabled: %v", err)
		client.Close()
		return nil
	}

	log.Print("Redis cache enabled")
	return client
}

// getCachedPokemon returns false for both cache misses and Redis failures so
// callers can safely fall back to the source API.
func getCachedPokemon(ctx context.Context, name string) (pokemon, bool) {
	if pokemonCache == nil {
		return pokemon{}, false
	}

	key := pokemonCacheKey(name)
	data, err := pokemonCache.Get(ctx, key).Bytes()
	if err == redis.Nil {
		return pokemon{}, false
	}
	if err != nil {
		log.Printf("Redis get %q: %v", key, err)
		return pokemon{}, false
	}

	var cached pokemon
	if err := json.Unmarshal(data, &cached); err != nil {
		log.Printf("Redis decode %q: %v", key, err)
		if err := pokemonCache.Del(ctx, key).Err(); err != nil {
			log.Printf("Redis delete invalid cache entry %q: %v", key, err)
		}
		return pokemon{}, false
	}

	return cached, true
}

// cachePokemon stores only successful source responses; cache write failures
// are logged but never turn a valid API response into an error.
func cachePokemon(ctx context.Context, name string, value pokemon) {
	if pokemonCache == nil {
		return
	}

	data, err := json.Marshal(value)
	if err != nil {
		log.Printf("encode Pokemon cache value: %v", err)
		return
	}

	key := pokemonCacheKey(name)
	if err := pokemonCache.Set(ctx, key, data, pokemonCacheTTL).Err(); err != nil {
		log.Printf("Redis set %q: %v", key, err)
	}
}

// pokemonCacheKey normalizes equivalent lookups and includes a version prefix
// so a future cached JSON shape can be invalidated by changing the version.
func pokemonCacheKey(name string) string {
	return "pokemon:v1:" + strings.ToLower(strings.TrimSpace(name))
}
