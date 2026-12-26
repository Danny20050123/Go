"use client";

import { useState } from "react";
import Leaderboard from "./leaderboard";

type Pokemon = {
  id: number;
  name: string;
  types: string[];
  score: number;
};

type Draft = {
  game_id: number;
  player_id: string;
  choices: Pokemon[];
  team: Pokemon[];
  picks: number;
  complete: boolean;
  total_score: number;
};

// This public URL is compiled into the browser bundle. It intentionally points
// to the API's browser-reachable address, not Docker's internal service name.
const apiURL = process.env.NEXT_PUBLIC_API_URL;

// DraftGame owns browser-only interaction state while leaving validation,
// scoring, and game persistence to the Go API.
export default function DraftGame() {
  const [draft, setDraft] = useState<Draft | null>(null);
  const [playerID, setPlayerID] = useState("");
  const [gameID, setGameID] = useState("");
  const [message, setMessage] = useState("Start a draft to receive three Pokemon choices.");
  const [isLoading, setIsLoading] = useState(false);
  const [leaderboardRefreshKey, setLeaderboardRefreshKey] = useState(0);

  // requestDraft keeps every draft request on the same configured API base URL
  // and turns non-success responses into visible UI messages.
  async function requestDraft(path: string, options?: RequestInit) {
    if (!apiURL) {
      throw new Error("NEXT_PUBLIC_API_URL is not configured.");
    }

    const response = await fetch(`${apiURL}${path}`, options);
    if (!response.ok) {
      throw new Error(await response.text());
    }

    return (await response.json()) as Draft;
  }

  // startDraft sends only the player's identifier; opening choices are created
  // on the server so the client cannot influence the random selection.
  async function startDraft() {
    const trimmedPlayerID = playerID.trim();
    if (!trimmedPlayerID) {
      setMessage("Enter a player ID before starting a draft.");
      return;
    }

    setIsLoading(true);
    try {
      const nextDraft = await requestDraft("/api/draft", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ player_id: trimmedPlayerID }),
      });
      setDraft(nextDraft);
      setGameID(String(nextDraft.game_id));
      setMessage("Choose one Pokemon. The backend will generate the next round.");
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "Could not start draft.");
    } finally {
      setIsLoading(false);
    }
  }

  // loadDraft lets a player resume PostgreSQL-backed progress after a refresh
  // or after the API container has restarted.
  async function loadDraft() {
    const parsedGameID = Number(gameID);
    if (!Number.isSafeInteger(parsedGameID) || parsedGameID < 1) {
      setMessage("Enter a valid game ID to load a draft.");
      return;
    }

    setIsLoading(true);
    try {
      const nextDraft = await requestDraft(`/api/draft/${parsedGameID}`);
      setDraft(nextDraft);
      setPlayerID(nextDraft.player_id);
      setMessage(nextDraft.complete ? "Loaded completed draft." : "Draft loaded. Choose one Pokemon.");
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "Could not load draft.");
    } finally {
      setIsLoading(false);
    }
  }

  // choosePokemon sends the selected ID to the game-specific endpoint. The API
  // validates that it is one of the three choices before saving it.
  async function choosePokemon(pokemonID: number) {
    setIsLoading(true);
    try {
      if (!draft) {
        throw new Error("Start a draft before choosing a Pokemon.");
      }

      const nextDraft = await requestDraft(`/api/draft/${draft.game_id}/picks`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ pokemon_id: pokemonID }),
      });
      setDraft(nextDraft);
      setMessage(nextDraft.complete ? "Draft complete!" : "Pokemon selected. Choose from the next round.");
      if (nextDraft.complete) {
        // A completed pick may change the player's best score, so refresh the
        // separate leaderboard component after the response is accepted.
        setLeaderboardRefreshKey((key) => key + 1);
      }
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "Could not save pick.");
    } finally {
      setIsLoading(false);
    }
  }

  return (
    <section className="draft-game">
      <div className="draft-summary">
        <p>{message}</p>
        {draft && <p>Player ID: {draft.player_id}</p>}
        {draft && <p>Game ID: {draft.game_id}</p>}
        <p>Picked: {draft?.picks ?? 0}/6</p>
        <p>Total score: {draft?.total_score ?? 0}</p>
      </div>

      <form
        onSubmit={(event) => {
          event.preventDefault();
          void startDraft();
        }}
      >
        <label htmlFor="player-id">Player ID</label>
        <input
          id="player-id"
          value={playerID}
          onChange={(event) => setPlayerID(event.target.value)}
          placeholder="For example: ash-ketchum"
          disabled={isLoading}
          required
        />
        <button type="submit" disabled={isLoading}>
          {isLoading ? "Loading..." : "Start new draft"}
        </button>
      </form>

      <form
        onSubmit={(event) => {
          event.preventDefault();
          void loadDraft();
        }}
      >
        <label htmlFor="game-id">Existing game ID</label>
        <input
          id="game-id"
          type="number"
          min="1"
          value={gameID}
          onChange={(event) => setGameID(event.target.value)}
          placeholder="For example: 12"
          disabled={isLoading}
        />
        <button type="submit" disabled={isLoading}>
          Load draft
        </button>
      </form>

      {draft && !draft.complete && (
        <>
          <h2>Choose one</h2>
          <div className="pokemon-grid">
            {draft.choices.map((pokemon) => (
              <article className="pokemon-card" key={pokemon.id}>
                <h3>{pokemon.name}</h3>
                <p>Types: {pokemon.types.join(", ")}</p>
                <p>Base-stat score: {pokemon.score}</p>
                <button disabled={isLoading} onClick={() => choosePokemon(pokemon.id)}>
                  Choose {pokemon.name}
                </button>
              </article>
            ))}
          </div>
        </>
      )}

      {draft && (
        <>
          <h2>Your team</h2>
          {draft.team.length === 0 ? (
            <p>No Pokemon selected yet.</p>
          ) : (
            <ol>
              {draft.team.map((pokemon) => (
                <li key={pokemon.id}>
                  {pokemon.name} — {pokemon.score}
                </li>
              ))}
            </ol>
          )}
        </>
      )}

      <Leaderboard refreshKey={leaderboardRefreshKey} />
    </section>
  );
}
