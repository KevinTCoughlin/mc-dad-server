import { Database } from "bun:sqlite";

interface ActivePlayerSession {
  id: number;
  joinedAtMs: number;
}

export interface StatsSummary {
  totalPlayerSeconds: number;
  totalServerSeconds: number;
  playerSessions: number;
  serverSessions: number;
}

export class StatsStore {
  private db: Database;
  private activePlayers = new Map<string, ActivePlayerSession>();
  private activeServerSession: { id: number; startedAtMs: number } | null = null;

  constructor(dbPath: string) {
    this.db = new Database(dbPath, { create: true });
    this.db.exec(`
      CREATE TABLE IF NOT EXISTS player_sessions (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        player TEXT NOT NULL,
        joined_at TEXT NOT NULL,
        left_at TEXT,
        duration_seconds INTEGER
      );
      CREATE TABLE IF NOT EXISTS server_sessions (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        started_at TEXT NOT NULL,
        stopped_at TEXT,
        duration_seconds INTEGER
      );
      CREATE INDEX IF NOT EXISTS idx_player_sessions_player ON player_sessions(player);
    `);
  }

  recordPlayerJoin(player: string, at: Date): void {
    if (this.activePlayers.has(player)) {
      return;
    }
    const result = this.db
      .query("INSERT INTO player_sessions (player, joined_at) VALUES (?, ?)")
      .run(player, at.toISOString());
    this.activePlayers.set(player, {
      id: Number(result.lastInsertRowid),
      joinedAtMs: at.getTime(),
    });
  }

  recordPlayerLeave(player: string, at: Date): void {
    const active = this.activePlayers.get(player);
    if (!active) {
      return;
    }
    const durationSeconds = this.calculateDurationSeconds(active.joinedAtMs, at.getTime());
    this.db
      .query("UPDATE player_sessions SET left_at = ?, duration_seconds = ? WHERE id = ?")
      .run(at.toISOString(), durationSeconds, active.id);
    this.activePlayers.delete(player);
  }

  recordServerStart(at: Date): void {
    if (this.activeServerSession !== null) {
      return;
    }
    const result = this.db
      .query("INSERT INTO server_sessions (started_at) VALUES (?)")
      .run(at.toISOString());
    this.activeServerSession = {
      id: Number(result.lastInsertRowid),
      startedAtMs: at.getTime(),
    };
  }

  recordServerStop(at: Date): void {
    // End any open player sessions when the server stops (e.g., if shutdown or
    // crash logs no individual "left the game" lines), matching PlayerTracker's
    // clearing of online players on serverStop.
    for (const player of Array.from(this.activePlayers.keys())) {
      this.recordPlayerLeave(player, at);
    }
    if (this.activeServerSession === null) {
      return;
    }
    const durationSeconds = this.calculateDurationSeconds(this.activeServerSession.startedAtMs, at.getTime());
    this.db
      .query("UPDATE server_sessions SET stopped_at = ?, duration_seconds = ? WHERE id = ?")
      .run(at.toISOString(), durationSeconds, this.activeServerSession.id);
    this.activeServerSession = null;
  }

  getSummary(now = new Date()): StatsSummary {
    const playerRow = this.db
      .query(
        "SELECT COALESCE(SUM(duration_seconds), 0) AS total_seconds, COUNT(*) AS sessions FROM player_sessions",
      )
      .get() as { total_seconds: number; sessions: number } | null;
    const serverRow = this.db
      .query(
        "SELECT COALESCE(SUM(duration_seconds), 0) AS total_seconds, COUNT(*) AS sessions FROM server_sessions",
      )
      .get() as { total_seconds: number; sessions: number } | null;

    let totalPlayerSeconds = playerRow?.total_seconds ?? 0;
    for (const active of this.activePlayers.values()) {
      totalPlayerSeconds += this.calculateDurationSeconds(active.joinedAtMs, now.getTime());
    }

    let totalServerSeconds = serverRow?.total_seconds ?? 0;
    if (this.activeServerSession !== null) {
      totalServerSeconds += this.calculateDurationSeconds(this.activeServerSession.startedAtMs, now.getTime());
    }

    return {
      totalPlayerSeconds,
      totalServerSeconds,
      playerSessions: playerRow?.sessions ?? 0,
      serverSessions: serverRow?.sessions ?? 0,
    };
  }

  /**
   * Ends the sessions that are still open, then closes the database. The
   * sidecar is stopped together with the server, often before it has read
   * the lines that say the players left and the server stopped. A session
   * left without an end is counted as zero seconds from then on.
   */
  close(at = new Date()): void {
    for (const player of Array.from(this.activePlayers.keys())) {
      this.recordPlayerLeave(player, at);
    }
    this.recordServerStop(at);
    this.db.close();
  }

  private calculateDurationSeconds(startMs: number, endMs: number): number {
    return Math.max(0, Math.floor((endMs - startMs) / 1000));
  }
}
