import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import { McServer } from "../../embedded/bun/runtime/server";
import { fakeRcon, settled, type FakeRcon } from "./helpers";

let rcon: FakeRcon | undefined;
let mc: McServer | undefined;
const log = console.log;
const warn = console.warn;

beforeEach(() => {
  delete process.env.RCON_BLOCKED_COMMANDS;
  delete process.env.RCON_RATE_LIMIT;
  delete process.env.RCON_RATE_BURST;
  console.log = () => {};
  console.warn = () => {};
});

afterEach(() => {
  console.log = log;
  console.warn = warn;
  mc?.shutdown();
  rcon?.stop();
  mc = undefined;
  rcon = undefined;
});

describe("connectRcon", () => {
  test("a wrong password ends the retries, and a later attempt can succeed", async () => {
    rcon = fakeRcon({ password: "changed" });
    mc = new McServer("127.0.0.1", rcon.port, "test-password");

    // This used to stay pending for ever, and every later connectRcon()
    // joined it: the serverStart reconnect could never happen.
    expect(await settled(mc.connectRcon(2, 10))).toEqual({ ok: false });
    expect(mc.rconConnected).toBe(false);

    rcon.stop();
    rcon = fakeRcon();
    (mc as any).rcon.port = rcon.port;
    expect(await settled(mc.connectRcon(2, 10))).toEqual({ ok: true });
    expect(await mc.command("list")).toBe("echo:list");
  });
});

describe("rate limit settings", () => {
  for (const [name, value] of [["RCON_RATE_LIMIT", "abc"], ["RCON_RATE_BURST", ""]] as const) {
    test(`${name}="${value}" falls back to the default instead of dropping every command`, async () => {
      process.env[name] = value;
      rcon = fakeRcon();
      mc = new McServer("127.0.0.1", rcon.port, "test-password");
      expect(await mc.connectRcon(1, 10)).toBe(true);

      expect(await mc.command("list")).toBe("echo:list");
    });
  }

  test("the burst still limits", async () => {
    process.env.RCON_RATE_LIMIT = "1";
    process.env.RCON_RATE_BURST = "3";
    rcon = fakeRcon();
    mc = new McServer("127.0.0.1", rcon.port, "test-password");
    expect(await mc.connectRcon(1, 10)).toBe(true);

    const replies = await Promise.all([1, 2, 3, 4, 5].map((n) => mc!.command(`say ${n}`)));

    expect(replies).toEqual(["echo:say 1", "echo:say 2", "echo:say 3", "", ""]);
  });
});
