// Runs the whole sidecar (runtime/index.ts) in a temporary server directory
// and drives it through logs/latest.log.

import { afterEach, describe, expect, test } from "bun:test";
import { renameSync, writeFileSync } from "node:fs";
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
