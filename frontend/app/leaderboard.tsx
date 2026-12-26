"use client";

import { useEffect, useState } from "react";

type LeaderboardEntry = {
  rank: number;
  player_id: string;
  high_score: number;
  achieved_at: string;
};

// The leaderboard is fetched in the browser from the same public API base URL
// used by the interactive draft component.
const apiURL = process.env.NEXT_PUBLIC_API_URL;

// Leaderboard reloads when DraftGame increments refreshKey after a completed
// game, keeping the ranking separate from draft interaction state.
export default function Leaderboard({ refreshKey }: { refreshKey: number }) {
  const [entries, setEntries] = useState<LeaderboardEntry[]>([]);
  const [message, setMessage] = useState("Loading leaderboard...");

  useEffect(() => {
    let cancelled = false;

    // The cancellation flag prevents a late network response from updating this
    // component after React has removed it from the page.
    async function loadLeaderboard() {
      if (!apiURL) {
        if (!cancelled) {
          setMessage("NEXT_PUBLIC_API_URL is not configured.");
        }
        return;
      }

      try {
        const response = await fetch(`${apiURL}/api/leaderboard`);
        if (!response.ok) {
          throw new Error(await response.text());
        }

        const nextEntries = (await response.json()) as LeaderboardEntry[];
        if (!cancelled) {
          setEntries(nextEntries);
          setMessage(nextEntries.length === 0 ? "No completed drafts yet." : "");
        }
      } catch (error) {
        if (!cancelled) {
          setMessage(error instanceof Error ? error.message : "Could not load leaderboard.");
        }
      }
    }

    void loadLeaderboard();
    return () => {
      cancelled = true;
    };
  }, [refreshKey]);

  return (
    <section className="leaderboard">
      <h2>Leaderboard</h2>
      {message ? (
        <p>{message}</p>
      ) : (
        <table>
          <thead>
            <tr>
              <th>Rank</th>
              <th>Player</th>
              <th>High score</th>
              <th>Achieved</th>
            </tr>
          </thead>
          <tbody>
            {entries.map((entry) => (
              <tr key={entry.player_id}>
                <td>{entry.rank}</td>
                <td>{entry.player_id}</td>
                <td>{entry.high_score}</td>
                <td>{new Date(entry.achieved_at).toLocaleDateString()}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
}
