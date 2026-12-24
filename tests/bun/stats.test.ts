import { Database } from "bun:sqlite";
import { expect, test } from "bun:test";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { StatsStore } from "../../embedded/bun/runtime/stats";
import { logLine, startSidecar, waitFor } from "./helpers";

test("closing the store ends the sessions that are open", () => {
  const dir = mkdtempSync(join(tmpdir(), "mcd-stats-"));
  try {
    const path = join(dir, "admin.sqlite");
    const start = new Date("2026-01-01T00:00:00Z");
    const stats = new StatsStore(path);
    stats.recordServerStart(start);
    stats.recordPlayerJoin("Steve", start);
    stats.recordPlayerJoin("Alex", start);
    stats.recordPlayerLeave("Alex", new Date(start.getTime() + 10_000));

    stats.close(new Date(start.getTime() + 60_000));

    // The next run of the sidecar reads the totals from the database.
    const next = new StatsStore(path);
    expect(next.getSummary()).toEqual({
      totalPlayerSeconds: 70,
      totalServerSeconds: 60,
      playerSessions: 2,
      serverSessions: 1,
    });
    next.close();
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("stopping the server ends open player sessions so uptime stops accruing and rejoins are recorded", () => {
  const dir = mkdtempSync(join(tmpdir(), "mcd-stats-stop-"));
  try {
    const path = join(dir, "admin.sqlite");
    const t0 = new Date("2026-01-01T00:00:00Z");
    const tStop = new Date(t0.getTime() + 60_000);
    const tDownCheck = new Date(t0.getTime() + 3_600_000);
    const tRestart = new Date(t0.getTime() + 3_660_000);
    const tLeave = new Date(tRestart.getTime() + 45_000);

    const stats = new StatsStore(path);
    stats.recordServerStart(t0);
    stats.recordPlayerJoin("Steve", t0);
    stats.recordServerStop(tStop);

    // While the server is stopped, player uptime must not keep growing.
    expect(stats.getSummary(tDownCheck)).toEqual({
      totalPlayerSeconds: 60,
      totalServerSeconds: 60,
      playerSessions: 1,
      serverSessions: 1,
    });

    // When the server starts again and Steve rejoins, a second session is recorded.
    stats.recordServerStart(tRestart);
    stats.recordPlayerJoin("Steve", tRestart);
    stats.recordPlayerLeave("Steve", tLeave);
    stats.recordServerStop(tLeave);

    expect(stats.getSummary(tLeave)).toEqual({
      totalPlayerSeconds: 105,
      totalServerSeconds: 105,
      playerSessions: 2,
      serverSessions: 2,
    });
    stats.close(tLeave);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("a sidecar stopped with SIGTERM keeps the uptime of the sessions it had open", async () => {
  const sidecar = await startSidecar();
  try {
    sidecar.appendLog(logLine('Done (3.2s)! For help, type "help"') + logLine("Steve joined the game"));
    expect(await waitFor(() => sidecar.events().some((e) => e.event === "playerJoin"))).toBe(true);
    await Bun.sleep(1100);

    expect(await sidecar.stop()).toBe(0);

    const db = new Database(join(sidecar.bunDir, "admin.sqlite"), { readonly: true });
    const players = db.query("SELECT player, duration_seconds AS seconds FROM player_sessions").all() as any[];
    const servers = db.query("SELECT duration_seconds AS seconds FROM server_sessions").all() as any[];
    db.close();
    expect(players.map((row) => row.player)).toEqual(["Steve"]);
    expect(players[0].seconds).toBeGreaterThanOrEqual(1);
    expect(servers.length).toBe(1);
    expect(servers[0].seconds).toBeGreaterThanOrEqual(1);
  } finally {
    sidecar.cleanup();
  }
});
