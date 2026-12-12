import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import { McServer } from "../../embedded/bun/runtime/server";
import { TYPE_AUTH_RESPONSE, TYPE_RESPONSE, fakeRcon, packet, settled, waitFor, type FakeRcon } from "./helpers";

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

describe("a lost RCON connection", () => {
  test("is opened again while the server runs", async () => {
    let close = true;
    rcon = fakeRcon({
      onCommand(socket, id, body) {
        if (close) {
          close = false;
          socket.end();
          return;
        }
        socket.write(packet(id, TYPE_RESPONSE, `echo:${body}`));
      },
    });
    mc = new McServer("127.0.0.1", rcon.port, "test-password");
    expect(await mc.connectRcon(1, 10)).toBe(true);

    expect(await settled(mc.command("first"))).toEqual({ error: "RCON connection closed" });
    expect(mc.rconConnected).toBe(false);

    // Nothing but a "Done" line in the log used to connect again.
    expect(await waitFor(() => mc!.rconConnected, 4000)).toBe(true);
    expect(await mc.command("second")).toBe("echo:second");
    expect(rcon.connections).toBe(2);
  });

  test("is retried more and more slowly when every new connection is closed at once", async () => {
    rcon = fakeRcon({
      onAuth(socket, id) {
        socket.write(packet(id, TYPE_AUTH_RESPONSE, ""));
        setTimeout(() => socket.end(), 20);
      },
    });
    mc = new McServer("127.0.0.1", rcon.port, "test-password");
    expect(await mc.connectRcon(1, 10)).toBe(true);

    // Waits of 1 s, then 2 s, then 4 s: connections at about 0, 1 and 3
    // seconds. One a second, as it was, makes four or five by now.
    await Bun.sleep(3700);

    expect(rcon.connections).toBeGreaterThanOrEqual(2);
    expect(rcon.connections).toBeLessThanOrEqual(3);
  });

  test("is left alone when the log says the server is stopping", async () => {
    rcon = fakeRcon({
      onCommand(socket) {
        socket.end();
      },
    });
    mc = new McServer("127.0.0.1", rcon.port, "test-password");
    expect(await mc.connectRcon(1, 10)).toBe(true);

    await mc.events.emit("serverStop", { timestamp: new Date() });
    await settled(mc.command("first"));
    await Bun.sleep(1500);

    expect(mc.rconConnected).toBe(false);
    expect(rcon.connections).toBe(1);
  });
});

describe("commands", () => {
  test("one with a NUL or a line break is refused before the blocklist is asked", async () => {
    rcon = fakeRcon();
    mc = new McServer("127.0.0.1", rcon.port, "test-password");
    expect(await mc.connectRcon(1, 10)).toBe(true);

    // The blocklist sees the name "stop\0x", which is not on it. The server
    // would run "stop".
    expect(await mc.command("stop\u0000x")).toBe("");
    expect(await mc.command("say a\nsay b")).toBe("");
    expect(await mc.command("list")).toBe("echo:list");
    expect(rcon.commands).toEqual(["list"]);
  });
});

describe("rate limit settings", () => {
  const unusable = [
    ["RCON_RATE_LIMIT", "abc"], ["RCON_RATE_BURST", ""],
    // Each of these let no command through: no token to start with, or none ever added.
    ["RCON_RATE_BURST", "0"], ["RCON_RATE_BURST", "-1"], ["RCON_RATE_BURST", "0.5"],
    ["RCON_RATE_LIMIT", "12abc"], ["RCON_RATE_LIMIT", "1e3"],
  ] as const;
  for (const [name, value] of unusable) {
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
