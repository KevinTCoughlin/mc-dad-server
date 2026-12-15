import { afterEach, describe, expect, test } from "bun:test";
import { RconClient } from "../../embedded/bun/runtime/rcon";
import {
  TYPE_AUTH,
  TYPE_AUTH_RESPONSE,
  TYPE_COMMAND,
  TYPE_RESPONSE,
  fakeRcon,
  packet,
  paperReply,
  settled,
  type FakeRcon,
} from "./helpers";

const PASSWORD = "test-password";
const FAST = { authMs: 300, commandMs: 300 };

let server: FakeRcon | undefined;
let client: RconClient | undefined;

afterEach(() => {
  client?.disconnect();
  server?.stop();
  client = undefined;
  server = undefined;
});

async function connected(options: Parameters<typeof fakeRcon>[0] = {}): Promise<RconClient> {
  server = fakeRcon(options);
  client = new RconClient("127.0.0.1", server.port, PASSWORD, FAST);
  await client.connect();
  return client;
}

describe("connect", () => {
  test("a wrong password rejects, and the connection is closed", async () => {
    server = fakeRcon({ password: "something else" });
    client = new RconClient("127.0.0.1", server.port, PASSWORD, FAST);

    // The server answers a wrong password with id -1 and keeps the
    // connection open. That answer was never matched to the auth request,
    // so connect() stayed pending and RCON was never tried again.
    expect(await settled(client.connect())).toEqual({ error: "RCON authentication failed" });
    expect(client.isConnected).toBe(false);
    await Bun.sleep(50);
    expect(server.open.size).toBe(0);
  });

  test("disconnect() while the connection is on its way: the client stays down", async () => {
    server = fakeRcon();
    client = new RconClient("127.0.0.1", server.port, PASSWORD, FAST);

    const connecting = settled(client.connect());
    client.disconnect();

    expect(await connecting).toEqual({ error: "RCON connection attempt was replaced" });
    expect(client.isConnected).toBe(false);
    await Bun.sleep(50);
    expect(server.open.size).toBe(0);
  });

  test("two connect() calls at once both settle, and one connection is left", async () => {
    server = fakeRcon();
    client = new RconClient("127.0.0.1", server.port, PASSWORD, FAST);

    const [first, second] = await Promise.all([settled(client.connect()), settled(client.connect())]);

    expect(first).toEqual({ error: "RCON connection attempt was replaced" });
    expect(second).toEqual({ ok: undefined });
    expect(await settled(client.command("list"))).toEqual({ ok: "echo:list" });
    await Bun.sleep(50);
    expect(server.open.size).toBe(1);
  });

  test("an auth response with another request's id is not a login", async () => {
    server = fakeRcon({
      onAuth(socket, id) {
        socket.write(packet(id + 100, TYPE_AUTH_RESPONSE, ""));
      },
    });
    client = new RconClient("127.0.0.1", server.port, PASSWORD, FAST);

    expect(await settled(client.connect())).toEqual({ error: "RCON authentication timed out" });
    expect(client.isConnected).toBe(false);
  });

  test("a server that never answers the password times out", async () => {
    server = fakeRcon({ onAuth() {} });
    client = new RconClient("127.0.0.1", server.port, PASSWORD, FAST);

    expect(await settled(client.connect())).toEqual({ error: "RCON authentication timed out" });
  });

  test("bytes left from a connection that died mid-response do not reach the next one", async () => {
    const c = await connected({
      onCommand(socket, id) {
        socket.write(packet(id, TYPE_RESPONSE, "cut off").subarray(0, 14));
        socket.end();
      },
    });
    expect(await settled(c.command("list"))).toEqual({ error: "RCON connection closed" });

    server!.stop();
    server = fakeRcon();
    (c as any).port = server.port;
    expect(await settled(c.connect())).toEqual({ ok: undefined });
    expect(await settled(c.command("list"))).toEqual({ ok: "echo:list" });
  });
});

describe("framing", () => {
  // A size field below 10 moved the read position backwards or not at all:
  // -4 made the read loop spin for ever, which froze the whole sidecar.
  for (const size of [-100, -4, 0, 9, 0x7fffffff]) {
    test(`a packet claiming size ${size} ends the connection`, async () => {
      const c = await connected({
        onCommand(socket, id) {
          const bad = Buffer.alloc(32);
          bad.writeInt32LE(size, 0);
          bad.writeInt32LE(id, 4);
          socket.write(bad);
        },
      });

      expect(await settled(c.command("list"))).toEqual({ error: `RCON protocol error: packet size ${size}` });
      expect(c.isConnected).toBe(false);
    });
  }

  test("a response split into single bytes, and two packets in one write", async () => {
    const c = await connected({
      async onCommand(socket, id, body) {
        if (body === "split") {
          for (const byte of packet(id, TYPE_RESPONSE, "one byte at a time")) {
            socket.write(Buffer.from([byte]));
            socket.flush();
            await Bun.sleep(0);
          }
        } else {
          // A packet for a request nobody is waiting on, then the real one.
          socket.write(Buffer.concat([packet(9999, TYPE_RESPONSE, "stray"), packet(id, TYPE_RESPONSE, "merged")]));
        }
      },
    });

    expect(await settled(c.command("split"))).toEqual({ ok: "one byte at a time" });
    expect(await settled(c.command("merge"))).toEqual({ ok: "merged" });
  });
});

describe("command", () => {
  test("commands sent together reach the server one at a time", async () => {
    // Two players joining in the same log poll produce two commands in the
    // same tick. Written back to back they arrive in one read, and the
    // server drops the connection.
    const c = await connected();

    const replies = await settled(Promise.all(["say a", "say b", "say c", "say d"].map((cmd) => c.command(cmd))));

    expect(replies).toEqual({ ok: ["echo:say a", "echo:say b", "echo:say c", "echo:say d"] });
    expect(server!.commands).toEqual(["say a", "say b", "say c", "say d"]);
    expect(server!.dropped).toBe(0);
    expect(c.isConnected).toBe(true);
  });

  test("a command longer than the server reads is refused, and the connection survives", async () => {
    const c = await connected();

    const result = await settled(c.command("say " + "x".repeat(1500)));

    expect(result).toEqual({ error: "RCON command too long (1504 bytes, the server accepts 1446)" });
    expect(server!.dropped).toBe(0);
    expect(await settled(c.command("say " + "x".repeat(1442)))).toEqual({ ok: "echo:say " + "x".repeat(1442) });
  });

  test("a response that never comes times out and ends the connection; a new one works", async () => {
    let lose = true;
    const c = await connected({
      onCommand(socket, id, body) {
        if (lose) {
          lose = false;
          return;
        }
        socket.write(packet(id, TYPE_RESPONSE, `echo:${body}`));
      },
    });
    const drops: string[] = [];
    c.onDrop = (error) => drops.push(error.message);

    // The command queued behind the lost one waited as long: it is rejected
    // with it, and was never sent.
    const [lost, behind] = await Promise.all([settled(c.command("lost")), settled(c.command("behind"))]);

    expect(lost).toEqual({ error: "RCON command timed out" });
    expect(behind).toEqual({ error: "RCON command timed out" });
    // The server has not answered "lost" yet. A second request sent now
    // could reach it in the same read as the first, and it closes the
    // connection for that. So the client closes it and says so.
    expect(c.isConnected).toBe(false);
    expect(drops).toEqual(["RCON command timed out"]);
    expect(await settled(c.command("refused"))).toEqual({ error: "RCON not connected" });

    await c.connect();
    expect(await settled(c.command("next"))).toEqual({ ok: "echo:next" });
    expect(server!.commands).toEqual(["lost", "next"]);
    expect(server!.dropped).toBe(0);
  });

  test("a command with a NUL or a line break is refused, and the connection survives", async () => {
    const c = await connected();

    // The server runs what is in front of the NUL: "stop".
    for (const cmd of ["stop\u0000 harmless", "say a\nsay b", "say a\r"]) {
      expect({ cmd, result: await settled(c.command(cmd)) }).toEqual({
        cmd,
        result: { error: "RCON command contains a NUL or a line break" },
      });
    }
    expect(await settled(c.command("list"))).toEqual({ ok: "echo:list" });
    expect(server!.commands).toEqual(["list"]);
  });

  test("the server closing rejects everything waiting, and onDrop hears of it once", async () => {
    const c = await connected({
      onCommand(socket) {
        socket.end();
      },
    });
    const drops: string[] = [];
    c.onDrop = (error) => drops.push(error.message);

    const results = await Promise.all([settled(c.command("a")), settled(c.command("b"))]);

    expect(results).toEqual([{ error: "RCON connection closed" }, { error: "RCON connection closed" }]);
    expect(await settled(c.command("c"))).toEqual({ error: "RCON not connected" });
    await Bun.sleep(50);
    expect(drops).toEqual(["RCON connection closed"]);
  });

  test("disconnect() is not a drop", async () => {
    const c = await connected();
    const drops: string[] = [];
    c.onDrop = (error) => drops.push(error.message);

    c.disconnect();
    await Bun.sleep(50);

    expect(drops).toEqual([]);
  });

  test("an auth response is not taken for a command response", async () => {
    const c = await connected({
      onCommand(socket, id, body) {
        socket.write(Buffer.concat([packet(id, TYPE_AUTH_RESPONSE, "not this"), packet(id, TYPE_RESPONSE, `echo:${body}`)]));
      },
    });

    expect(await settled(c.command("list"))).toEqual({ ok: "echo:list" });
  });
});

describe("replies over 4096 characters", () => {
  // Paper cuts a reply into packets of 4096 characters: `list` with many
  // players, `help`, a long `whitelist list`. The client took the first
  // packet as the whole reply, and the rest answered the next command.
  test("a 10 KB reply in three packets comes back whole, and the next command gets its own", async () => {
    const big = Array.from({ length: 1000 }, (_, i) => `player${String(i).padStart(3, "0")}`).join(", ").slice(0, 10_240);
    // Three packets: 4096 + 4096 + 2048 characters, 14 bytes of framing each.
    expect(paperReply(1, big).length).toBe(3 * 14 + 10_240);
    const c = await connected({
      onCommand(socket, id, body) {
        socket.write(paperReply(id, body === "list" ? big : `echo:${body}`));
      },
    });

    expect(await settled(c.command("list"))).toEqual({ ok: big });
    expect(await settled(c.command("say hi"))).toEqual({ ok: "echo:say hi" });
    expect(server!.dropped).toBe(0);
    expect(c.isConnected).toBe(true);
  });

  test("the end of a reply is found when it fills its last packet, and when it is empty", async () => {
    const exact = "x".repeat(2 * 4096);
    const c = await connected({
      onCommand(socket, id, body) {
        socket.write(paperReply(id, body === "exact" ? exact : ""));
      },
    });

    expect(await settled(c.command("exact"))).toEqual({ ok: exact });
    expect(await settled(c.command("empty"))).toEqual({ ok: "" });
    // auth, then for each command the command and one marker.
    expect(server!.requests.map((r) => r.type)).toEqual([TYPE_AUTH, TYPE_COMMAND, TYPE_RESPONSE, TYPE_COMMAND, TYPE_RESPONSE]);
  });

  test("characters past one byte, and one cut between two packets, come back whole", async () => {
    const reply = "é€😀".repeat(3000);
    const c = await connected({
      onCommand(socket, id) {
        const bytes = Buffer.from(reply, "utf-8");
        // Cut inside the first "€" past the 4096th byte.
        const cut = bytes.indexOf(Buffer.from("€"), 4096) + 1;
        const raw = (part: Buffer) => {
          const head = Buffer.alloc(12);
          head.writeInt32LE(10 + part.length, 0);
          head.writeInt32LE(id, 4);
          head.writeInt32LE(TYPE_RESPONSE, 8);
          return Buffer.concat([head, part, Buffer.alloc(2)]);
        };
        socket.write(Buffer.concat([raw(bytes.subarray(0, cut)), raw(bytes.subarray(cut))]));
      },
    });

    expect(await settled(c.command("list"))).toEqual({ ok: reply });
  });

  test("the marker leaves only after the reply has started, so it never shares a read with the command", async () => {
    let seenWhileWorking: number[] = [];
    const c = await connected({
      async onCommand(socket, id, body) {
        // A slow command: the server is still running it.
        await Bun.sleep(100);
        seenWhileWorking = server!.requests.map((r) => r.type);
        socket.write(paperReply(id, `echo:${body}`.repeat(1000)));
      },
    });

    expect(await settled(c.command("list"))).toEqual({ ok: "echo:list".repeat(1000) });
    expect(seenWhileWorking).toEqual([TYPE_AUTH, TYPE_COMMAND]);
    expect(server!.dropped).toBe(0);
  });

  test("a server that never answers the marker times the command out", async () => {
    const c = await connected({
      onCommand(socket, id) {
        socket.write(packet(id, TYPE_RESPONSE, "partial"));
        // Hold the connection so the marker is read but never answered.
        return new Promise(() => {});
      },
    });

    expect(await settled(c.command("list"))).toEqual({ error: "RCON command timed out" });
  });
});

describe("request ids", () => {
  // The id field is a signed 32-bit integer. Past 2^31 - 1 the counter
  // could not be written into a packet, and every command failed.
  test("wrap from 2^31 - 1 back to 1, and stay positive", async () => {
    const c = await connected();
    (c as any).requestId = 0x7fffffff - 2;

    for (const cmd of ["a", "b", "c"]) {
      expect(await settled(c.command(cmd))).toEqual({ ok: `echo:${cmd}` });
    }

    const ids = server!.requests.slice(1).map((r) => r.id);
    // a, marker, b, marker, c, marker
    expect(ids).toEqual([0x7ffffffe, 0x7fffffff, 1, 2, 3, 4]);
  });
});
