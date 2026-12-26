# 82-0

Poké Draft is a Pokémon drafting game. This repository is a monorepo with a
Next.js frontend and a Go backend.

## Local development

### Docker services

To run PostgreSQL, Redis, the Go API, and the Next.js frontend together with
Docker Compose, first
create your local environment file:

```powershell
Copy-Item .env.example .env
```

Edit `.env` and replace `replace_with_a_local_dev_password` with a password
made of letters, numbers, and underscores. Then start the services:

```powershell
docker compose up --build
```

The frontend is available at http://localhost:3000 and the API is available at
http://localhost:8080. PostgreSQL and Redis are kept on the internal Docker
network and are not exposed as Windows host ports.

Start the backend:

```powershell
cd backend
$env:DATABASE_URL = "postgres://pokemon_game:YOUR_PASSWORD@localhost:5432/pokemon_draft?sslmode=disable"
# Set this only after Redis is running locally:
# $env:REDIS_URL = "redis://localhost:6379/0"
go run ./cmd/api
```

Start the frontend in a separate terminal:

```powershell
cd frontend
Copy-Item .env.local.example .env.local
npm run dev
```

Open http://localhost:3000. The page calls the Go backend for its health status
and Pokémon data. The backend requests PokéAPI and calculates the displayed
base-stat score; the frontend does not calculate scores.

The backend requires a local PostgreSQL database. When a player completes a
six-Pokémon draft, the backend saves the server-calculated total as that
player's high score. Replace `YOUR_PASSWORD` with the password you created for
the `pokemon_game` PostgreSQL role. Do not put this connection string in the
frontend because it contains the database password.

Redis caching is optional but recommended. When `REDIS_URL` points to a running
Redis server, successful PokéAPI responses are cached for 24 hours. If Redis is
unavailable, the backend logs the problem and fetches from PokéAPI instead.

## Current API

`GET /api/pokemon/{name}` returns a Pokémon's six base stats and its calculated
score. For example: http://localhost:8080/api/pokemon/pikachu

`GET /api/leaderboard` returns the top ten saved player high scores.

`POST /api/draft` creates a persistent draft and returns its `game_id`.
`GET /api/draft/{gameID}` loads that draft, and `POST /api/draft/{gameID}/picks`
records a validated pick for it.
