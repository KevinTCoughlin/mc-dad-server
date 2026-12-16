// Seeded fuzzing of the two parsers that read bytes another program wrote,
// the RCON packet framing and the log parser, and of the dashboard's
// whitelist names, which become an RCON command. Each run uses fixed seeds, so
// a failure names a seed and reproduces. FUZZ_ITERATIONS scales the runs
// up for a longer local session.

import { describe, expect, test } from "bun:test";
import { whitelistCommand } from "../../embedded/bun/runtime/admin";
import { EventBus } from "../../embedded/bun/runtime/events";
import { LogParser } from "../../embedded/bun/runtime/log-parser";
import { RconClient } from "../../embedded/bun/runtime/rcon";
import type { McEventName } from "../../embedded/bun/runtime/types";
import { fakeRcon, packet, paperChunks, paperReply, settled, TYPE_AUTH_RESPONSE, TYPE_RESPONSE } from "./helpers";

const SCALE = Math.max(1, Number(process.env.FUZZ_ITERATIONS ?? "1"));

/** mulberry32: small, seedable, good enough to pick test input. */
function rng(seed: number) {
  let a = seed >>> 0;
  const next = () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  const int = (lo: number, hi: number) => lo + Math.floor(next() * (hi - lo + 1));
  const pick = <T>(xs: readonly T[]): T => xs[int(0, xs.length - 1)];
  return { next, int, pick };
}
type Rng = ReturnType<typeof rng>;

// --- Log parser ---

const EVENTS: McEventName[] = ["playerJoin", "playerLeave", "chat", "playerDeath", "playerAdvancement", "serverStart", "serverStop"];

function recordingParser() {
  const events = new EventBus();
  const seen: Array<{ event: string; payload: any }> = [];
  for (const event of EVENTS) events.on(event, (payload: any) => void seen.push({ event, payload }));
  return { parser: new LogParser(events), seen };
}

const PREFIXES = [
  "[12:00:00] [Server thread/INFO]: ",
  "[12:00:00] [Async Chat Thread - #3/INFO]: ",
  "[12:00:00] [Server thread/WARN]: ",
  "[12:00:00] [",
  "[1:0:0] [x/INFO]: ",
  "",
];
const PIECES = [
  "Steve", ".BedrockKid", "Alex_2", "a b", " joined the game", " left the game", "<", ">", "<Steve> ",
  "[Not Secure] ", "[", "]", "/INFO]: ", " has made the advancement ", "[Diamonds!]", " was slain by ",
  " fell", " drowned", "Done (3.2s)! For help, type \"help\"", "Stopping server", "/", "\r", "\0", " ",
  "\u{1F600}", "\uD800", "é", "\\", "\"", "§c", "${x}", "@a", "run stop", "\t", " ",
];

function randomLine(r: Rng): string {
  let line = r.pick(PREFIXES);
  const parts = r.int(0, 12);
  for (let i = 0; i < parts; i++) {
    line += r.next() < 0.8 ? r.pick(PIECES) : String.fromCharCode(r.int(0, 0xffff));
  }
  return line;
}

describe("log parser fuzz", () => {
  test("never throws, and a player name is only ever a name", () => {
    const iterations = 20_000 * SCALE;
    for (let seed = 1; seed <= 4; seed++) {
      const r = rng(seed);
      const { parser, seen } = recordingParser();
      for (let i = 0; i < iterations / 4; i++) {
        const line = randomLine(r);
        try {
          parser.parseLine(line);
        } catch (err) {
          throw new Error(`seed ${seed}, line ${JSON.stringify(line)}: ${err}`);
        }
      }
      // A name ends up in commands scripts send (`say Welcome ${player}`),
      // so it must never hold a space, a bracket or a line break.
      for (const { event, payload } of seen) {
        if ("player" in payload) {
          expect({ seed, event, player: payload.player }).toEqual({
            seed,
            event,
            player: expect.stringMatching(/^[.\w]+$/),
          });
        }
      }
    }
  });

  // Lines a regex engine could backtrack on: near misses of each pattern.
  const PREFIX = "[12:00:00] [Server thread/INFO]: ";
  const shapes: Record<string, (n: number) => string> = {
    "thread of slashes": (n) => "[12:00:00] [" + "/".repeat(n),
    "thread of near-miss levels": (n) => "[12:00:00] [" + "x/INFO".repeat(n / 6),
    "name that never joins": (n) => PREFIX + "a".repeat(n) + " joined the gam",
    "chat without a closing >": (n) => PREFIX + "[Not Secure] <" + "a".repeat(n),
    "chat name of dots": (n) => PREFIX + "<" + ".".repeat(n) + ">",
    "death verb near misses": (n) => PREFIX + "Steve " + "was ".repeat(n / 4),
    "advancement of brackets": (n) => PREFIX + "Steve has made the advancement [" + "]x".repeat(n / 2),
    "start with a long number": (n) => PREFIX + "Done (" + "1.".repeat(n / 2),
    "long chat": (n) => PREFIX + "<Steve> " + "hi ".repeat(n / 3),
    "line separators": (n) => PREFIX + "Steve" + " ".repeat(n),
  };

  test("stays linear on 1 MB lines", () => {
    const time = (line: string) => {
      const { parser } = recordingParser();
      const start = performance.now();
      parser.parseLine(line);
      return performance.now() - start;
    };
    for (const [name, make] of Object.entries(shapes)) {
      const small = make(64 * 1024);
      const large = make(1024 * 1024);
      time(small); // warm up the regex compiler
      const tSmall = Math.max(time(small), 0.5);
      const tLarge = time(large);
      // 16x the input. Quadratic would be 256x; allow wide noise.
      expect({ name, ms: tLarge < 1000, ratio: tLarge / tSmall < 64 }).toEqual({ name, ms: true, ratio: true });
    }
  });
});

// --- Whitelist names ---

const NAME_PIECES = [
  ".", "*", "BE_", "Steve", "Cool", " ", "_", "Kid", "42", "@", "@a", "@e[type=item]", "\n", "\r", "\0", "§", "§c",
  '"', "\\", "é", "\u2028", "\u{1F600}", "\t", "#", "~", "ABCDEFGHIJKLMNOP",
];
const FUZZ_PREFIXES = [".", "*", "BE_", "~#", "+@", null];

describe("whitelist name fuzz", () => {
  test("a name becomes one safe argument of one whitelist command, or nothing", () => {
    const iterations = 50_000 * SCALE;
    const r = rng(7);
    const accepted = { java: 0, bedrock: 0 };
    for (let i = 0; i < iterations; i++) {
      const prefix = r.pick(FUZZ_PREFIXES);
      // Half start with the prefix, so the Bedrock path is reached often.
      let player = prefix !== null && r.next() < 0.5 ? prefix : "";
      const parts = r.int(0, 6);
      for (let p = 0; p < parts; p++) {
        player += r.next() < 0.85 ? r.pick(NAME_PIECES) : String.fromCharCode(r.int(0, 0xffff));
      }
      const mode = r.pick(["add", "remove"] as const);
      const command = whitelistCommand(mode, player, prefix);
      if (command === "") continue;

      const java = /^whitelist (add|remove) ([A-Za-z0-9_]{3,16})$/.exec(command);
      const bedrock = /^fwhitelist (add|remove) (?:"([^"\\]{1,16})"|([^\s"\\]{1,16}))$/.exec(command);
      const ok =
        /^[\x20-\x7e]+$/.test(command) &&
        (java !== null
          ? java[1] === mode && java[2] === player
          : bedrock !== null &&
            bedrock[1] === mode &&
            prefix !== null &&
            !(bedrock[2] ?? bedrock[3]).startsWith("@") &&
            (bedrock[2] ?? bedrock[3]).startsWith(prefix) &&
            /^[A-Za-z0-9 ]+$/.test((bedrock[2] ?? bedrock[3]).slice(prefix.length)));
      if (!ok) throw new Error(`iteration ${i}: ${JSON.stringify({ prefix, player, command })}`);
      accepted[java ? "java" : "bedrock"]++;
    }
    // The run reached both kinds of name, not only refusals.
    expect(accepted.java).toBeGreaterThan(iterations / 1000);
    expect(accepted.bedrock).toBeGreaterThan(iterations / 1000);
  });
});

// --- RCON framing ---

/** A packet with whatever size field, id and type the caller wants. */
function rawPacket(size: number, id: number, type: number, body: Buffer): Buffer {
  const buf = Buffer.alloc(12 + body.length + 2);
  buf.writeInt32LE(size, 0);
  buf.writeInt32LE(id, 4);
  buf.writeInt32LE(type, 8);
  body.copy(buf, 12);
  return buf;
}

function randomText(r: Rng, max: number): string {
  let s = "";
  const n = r.int(0, max);
  for (let i = 0; i < n; i++) {
    // No lone surrogates: UTF-8 cannot carry them, so they would not come back.
    const cp = r.int(0xa0, 0x1ffff);
    s += r.next() < 0.9 ? String.fromCharCode(r.int(0x20, 0x7e)) : String.fromCodePoint(cp >= 0xd800 && cp <= 0xdfff ? 0xfffd : cp);
  }
  return s;
}

/** Writes `bytes` in random pieces, yielding between them. */
async function dribble(r: Rng, socket: any, bytes: Buffer): Promise<void> {
  for (let i = 0; i < bytes.length; ) {
    const n = r.next() < 0.3 ? 1 : r.int(1, 512);
    socket.write(bytes.subarray(i, i + n));
    i += n;
    if (r.next() < 0.5) await Bun.sleep(0);
  }
}

describe("RCON framing fuzz", () => {
  test("every command gets its own body, through noise and any split", async () => {
    const rounds = 40 * SCALE;
    for (let seed = 1; seed <= rounds; seed++) {
      const r = rng(seed);
      const bodies = new Map<number, string>();
      const rcon = fakeRcon({
        onCommand: (socket, id) => {
          const body = randomText(r, r.pick([0, 10, 4096]));
          bodies.set(id, body);
          const noise: Buffer[] = [];
          for (let k = r.int(0, 3); k > 0; k--) {
            noise.push(
              r.pick([
                packet(id + 1000, TYPE_RESPONSE, "other request"),
                packet(id - 1, TYPE_RESPONSE, "stale"),
                packet(id, TYPE_AUTH_RESPONSE, "not a response"),
                packet(-1, TYPE_RESPONSE, ""),
              ]),
            );
          }
          return dribble(r, socket, Buffer.concat([...noise, packet(id, TYPE_RESPONSE, body)]));
        },
      });
      const client = new RconClient("127.0.0.1", rcon.port, "test-password", { authMs: 2000, commandMs: 2000 });
      try {
        await client.connect();
        const cmds = Array.from({ length: r.int(1, 4) }, (_, i) => `cmd${i}`);
        const results = await Promise.all(cmds.map((c) => settled(client.command(c), 5000)));
        // Request ids are 2, 3, ... after the auth packet's 1.
        expect({ seed, results }).toEqual({ seed, results: cmds.map((_, i) => ({ ok: bodies.get(i + 2)! })) });
      } finally {
        client.disconnect();
        rcon.stop();
      }
    }
  }, 60_000 * SCALE);

  // Replies past 4096 characters come in several packets. Cut them the way
  // Paper does (every 4096 characters) or at random bytes, even inside a
  // character, with noise between the packets: each command still gets its
  // whole reply, and the next command is not handed the rest of it.
  test("multi-packet replies come back whole, however they are cut", async () => {
    const rounds = 40 * SCALE;
    const rawPart = (id: number, part: Buffer) => rawPacket(10 + part.length, id, TYPE_RESPONSE, part);
    for (let seed = 1; seed <= rounds; seed++) {
      const r = rng(2_000_000 + seed);
      const replies: string[] = [];
      const rcon = fakeRcon({
        onCommand: (socket, id) => {
          const reply = randomText(r, r.pick([0, 4095, 4096, 4097, 8192, 12_288, 20_000]));
          let packets: Buffer[];
          if (r.next() < 0.5) {
            packets = [paperReply(id, reply)];
            // What Paper sends: a surrogate pair cut in two is lost before
            // it leaves the server.
            replies.push(paperChunks(reply).map((c) => Buffer.from(c, "utf-8").toString("utf-8")).join(""));
          } else {
            replies.push(reply);
            const bytes = Buffer.from(reply, "utf-8");
            packets = [];
            let at = 0;
            do {
              const n = r.int(1, 6000);
              packets.push(rawPart(id, bytes.subarray(at, at + n)));
              at += n;
            } while (at < bytes.length);
          }
          const stream: Buffer[] = [];
          for (const p of packets) {
            for (let k = r.int(0, 2); k > 0; k--) {
              stream.push(
                r.pick([
                  packet(id + 1000, TYPE_RESPONSE, "other request"),
                  packet(id - 1, TYPE_RESPONSE, "stale"),
                  packet(id, TYPE_AUTH_RESPONSE, "not a response"),
                  packet(-1, TYPE_RESPONSE, ""),
                ]),
              );
            }
            stream.push(p);
          }
          return dribble(r, socket, Buffer.concat(stream));
        },
      });
      const client = new RconClient("127.0.0.1", rcon.port, "test-password", { authMs: 2000, commandMs: 5000 });
      try {
        await client.connect();
        const cmds = Array.from({ length: r.int(1, 3) }, (_, i) => `cmd${i}`);
        const results = await Promise.all(cmds.map((c) => settled(client.command(c), 10_000)));
        expect({ seed, results, dropped: rcon.dropped }).toEqual({
          seed,
          results: replies.map((ok) => ({ ok })),
          dropped: 0,
        });
      } finally {
        client.disconnect();
        rcon.stop();
      }
    }
  }, 120_000 * SCALE);

  test("hostile bytes settle every command in time and never throw", async () => {
    const rounds = 60 * SCALE;
    for (let seed = 1; seed <= rounds; seed++) {
      const r = rng(1_000_000 + seed);
      const rcon = fakeRcon({
        onCommand: (socket, id) => {
          const parts: Buffer[] = [];
          for (let k = r.int(1, 4); k > 0; k--) {
            const body = Buffer.from(randomText(r, 64));
            const kind = r.int(0, 4);
            if (kind === 0) parts.push(Buffer.from(Array.from({ length: r.int(1, 64) }, () => r.int(0, 255))));
            else if (kind === 1) parts.push(rawPacket(r.pick([-1, 0, 9, -2147483648, 2147483647, 1024 * 1024 + 1]), id, 0, body));
            // Claims more bytes than follow: waits until the command times out.
            else if (kind === 2) parts.push(rawPacket(10 + body.length + r.int(1, 1000), id, 0, body));
            else if (kind === 3) parts.push(rawPacket(10 + body.length, r.int(-5, 5) + id, r.int(-1, 3), body));
            else parts.push(packet(id, TYPE_RESPONSE, body.toString()));
          }
          return dribble(r, socket, Buffer.concat(parts));
        },
      });
      const client = new RconClient("127.0.0.1", rcon.port, "test-password", { authMs: 1000, commandMs: 300 });
      try {
        await client.connect();
        const outcome = await settled(client.command("list"), 3000);
        expect({ seed, timedOut: outcome === "timeout" }).toEqual({ seed, timedOut: false });
      } finally {
        client.disconnect();
        rcon.stop();
      }
    }
  }, 120_000 * SCALE);

  test("the largest packet allowed arrives whole; one byte more ends the connection", async () => {
    const MAX = 1024 * 1024;
    for (const [size, ok] of [[MAX, true], [MAX + 1, false]] as const) {
      const r = rng(size);
      const body = Buffer.alloc(size - 10, 0x61);
      const rcon = fakeRcon({ onCommand: (socket, id) => dribble(r, socket, rawPacket(size, id, 0, body)) });
      const client = new RconClient("127.0.0.1", rcon.port, "test-password", { authMs: 1000, commandMs: 10_000 });
      try {
        await client.connect();
        const outcome = await settled(client.command("list"), 15_000);
        if (ok) expect(outcome).toEqual({ ok: body.toString() });
        else expect(outcome).toEqual({ error: `RCON protocol error: packet size ${size}` });
      } finally {
        client.disconnect();
        rcon.stop();
      }
    }
  }, 30_000);
});
