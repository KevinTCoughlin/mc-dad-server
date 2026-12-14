// Runs the whole sidecar (runtime/index.ts) in a temporary server directory
// and drives it through logs/latest.log.

import { afterEach, describe, expect, test } from "bun:test";
import { renameSync, writeFileSync } from "node:fs";
import { networkInterfaces } from "node:os";
import { logLine, startSidecar, waitFor, type Sidecar } from "./helpers";

let sidecar: Sidecar | undefined;

afterEach(() => {
  sidecar?.cleanup();
  sidecar = undefined;
});

const gameEvents = (s: Sidecar) => s.events().filter((e) => e.event !== "rconReady");

describe("log tail", () => {
  test("a multi-byte character cut in two by a poll is read whole", async () => {
    sidecar = await startSidecar();
    const line = Buffer.from(logLine("<Steve> snow ☃ man"));
    const cut = line.indexOf(Buffer.from("☃")) + 1;

    sidecar.appendLog(line.subarray(0, cut));
    await Bun.sleep(600); // more than one 250 ms poll
    sidecar.appendLog(line.subarray(cut));

    expect(await waitFor(() => gameEvents(sidecar!).length > 0)).toBe(true);
    expect(gameEvents(sidecar)).toEqual([{ event: "chat", player: "Steve", message: "snow ☃ man" }]);
  });

  test("CRLF line endings", async () => {
    sidecar = await startSidecar();

    sidecar.appendLog("[12:00:00] [Server thread/INFO]: Steve joined the game\r\n");

    expect(await waitFor(() => gameEvents(sidecar!).length > 0)).toBe(true);
    expect(gameEvents(sidecar)).toEqual([{ event: "playerJoin", player: "Steve" }]);
  });

  test("a rotated log is read from its start, even when it is already longer than the old one", async () => {
    // The log of a run that ended early is short. The server moves it away
    // at startup and writes a new one, which outgrows it within one poll.
    sidecar = await startSidecar({ log: logLine("old") });

    renameSync(sidecar.logPath, sidecar.logPath + ".1");
    writeFileSync(sidecar.logPath, logLine("Steve joined the game") + logLine("x".repeat(200)) + logLine("Alex joined the game"));

    expect(await waitFor(() => gameEvents(sidecar!).length >= 2)).toBe(true);
    expect(gameEvents(sidecar)).toEqual([
      { event: "playerJoin", player: "Steve" },
      { event: "playerJoin", player: "Alex" },
    ]);
  });
});

// An address of this machine that is not loopback, or undefined on a host
// with none.
function outsideAddress(): string | undefined {
  for (const list of Object.values(networkInterfaces())) {
    for (const a of list ?? []) {
      if (a.family === "IPv4" && !a.internal) return a.address;
    }
  }
  return undefined;
}

describe("dashboard settings", () => {
  // start.sh stopped passing MC_ADMIN_HOST and MC_ADMIN_PORT (#101), so an
  // empty `MC_ADMIN_HOST=` line in bun-scripts/.env reaches the dashboard.
  // Bun.serve binds an empty hostname to every interface, and the dashboard
  // has no login.
  test("an empty MC_ADMIN_HOST keeps the dashboard on 127.0.0.1", async () => {
    sidecar = await startSidecar({ env: { MC_ADMIN_HOST: "" } });

    expect(sidecar.output()).toContain("Dashboard running at http://127.0.0.1:");
    expect((await fetch(`${sidecar.adminUrl}/`)).ok).toBe(true);

    const outside = outsideAddress();
    if (outside !== undefined) {
      const port = new URL(sidecar.adminUrl).port;
      const reached = await fetch(`http://${outside}:${port}/`, { signal: AbortSignal.timeout(2000) }).then(
        () => true,
        () => false,
      );
      expect(reached).toBe(false);
    }
  });

  test("an empty or invalid MC_ADMIN_PORT falls back to 8080", async () => {
    for (const value of ["", "abc", "0", "70000"]) {
      sidecar = await startSidecar({ env: { MC_ADMIN_PORT: value } });
      // 8080 may be taken on the test machine; either way it is the port tried.
      expect(sidecar.output()).toMatch(/Dashboard (running at|could not listen on) http:\/\/127\.0\.0\.1:8080\b/);
      sidecar.cleanup();
      sidecar = undefined;
    }
  });
});
