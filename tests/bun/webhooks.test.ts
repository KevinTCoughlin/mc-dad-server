// The webhook server, with the example script's routes on it: the script
// every new install starts with.

import { afterEach, beforeEach, expect, test } from "bun:test";
import { resolve } from "node:path";
import { McServer } from "../../embedded/bun/runtime/server";
import { WebhookServer } from "../../embedded/bun/runtime/webhooks";
import { fakeRcon, freePort, type FakeRcon } from "./helpers";

let rcon: FakeRcon;
let mc: McServer;
let base: string;

beforeEach(async () => {
  rcon = fakeRcon();
  const port = freePort();
  process.env.WEBHOOK_HOST = "127.0.0.1";
  process.env.WEBHOOK_PORT = String(port);
  delete process.env.RCON_BLOCKED_COMMANDS;
  base = `http://127.0.0.1:${port}`;

  mc = new McServer("127.0.0.1", rcon.port, "test-password");
  (globalThis as any).mc = mc;
  // A new query string each time, so the script runs again for each test.
  await import(`${resolve(import.meta.dir, "../../embedded/bun/scripts/example.ts")}?${port}`);
  expect(await mc.connectRcon(1, 10)).toBe(true);
});

afterEach(() => {
  mc.shutdown();
  rcon.stop();
  delete (globalThis as any).mc;
});

const say = (body: string | Uint8Array) => fetch(`${base}/api/say`, { method: "POST", body });

test("POST /api/say broadcasts one line of text", async () => {
  const res = await say(JSON.stringify({ message: "  Dinner is ready!  " }));

  expect(res.status).toBe(200);
  expect(rcon.commands).toEqual(["say Dinner is ready!"]);
});

test("POST /api/say refuses anything else", async () => {
  const refused: unknown[] = [
    null,
    {},
    { message: "" },
    { message: 42 },
    { message: ["hi"] },
    { message: { toString: 1 } },
    // A second line would be written to the server log as if the server
    // had logged it, and the sidecar reads events from that log.
    { message: "hi\n[12:00:00] [Server thread/INFO]: Notch joined the game" },
    { message: "hi\r\nthere" },
    { message: "nul\u0000" },
    { message: "x".repeat(257) },
  ];
  for (const body of refused) {
    const res = await say(JSON.stringify(body));
    expect({ body, status: res.status }).toEqual({ body, status: 400 });
  }
  expect((await say("{not json")).status).toBe(400);
  expect(rcon.commands).toEqual([]);
});

test("routes match on exact path and method", async () => {
  expect((await fetch(`${base}/api/players`)).status).toBe(200);
  expect((await fetch(`${base}/api/players/`)).status).toBe(404);
  expect((await fetch(`${base}/api/say`)).status).toBe(404);
  expect((await fetch(`${base}/api/players`, { method: "DELETE" })).status).toBe(404);
});

test("a body larger than 1 MiB is refused before a handler reads it", async () => {
  const res = await say(new Uint8Array(2 * 1024 * 1024).fill(0x20));

  expect(res.status).toBe(413);
});

test("an empty WEBHOOK_HOST binds 127.0.0.1, not every interface", () => {
  // A `WEBHOOK_HOST=` line in .env. Bun.serve binds an empty hostname to
  // every interface.
  process.env.WEBHOOK_HOST = "";
  process.env.WEBHOOK_PORT = String(freePort());
  const lines: string[] = [];
  const { log, warn } = console;
  console.log = (...args: unknown[]) => lines.push(args.join(" "));
  console.warn = (...args: unknown[]) => lines.push(args.join(" "));
  const server = new WebhookServer();
  try {
    server.start();
  } finally {
    console.log = log;
    console.warn = warn;
    server.stop();
  }
  expect(lines).toEqual([`[mc-scripts] Webhook server listening on 127.0.0.1:${process.env.WEBHOOK_PORT}`]);
});
