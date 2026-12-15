// Test helpers for the Bun sidecar. Everything here listens on 127.0.0.1 and
// a random high port: the tests must never reach a real server's RCON port.

import { appendFileSync, cpSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

export function packet(id: number, type: number, body: string): Buffer {
  const bodyBuf = Buffer.from(body, "utf-8");
  const size = 4 + 4 + bodyBuf.length + 2;
  const buf = Buffer.alloc(4 + size);
  buf.writeInt32LE(size, 0);
  buf.writeInt32LE(id, 4);
  buf.writeInt32LE(type, 8);
  bodyBuf.copy(buf, 12);
  return buf;
}

export const TYPE_AUTH = 3;
export const TYPE_COMMAND = 2;
export const TYPE_AUTH_RESPONSE = 2;
export const TYPE_RESPONSE = 0;

/** Paper's packet size: RconClient.sendCmdResponse cuts every 4096 chars. */
export const PAPER_CHUNK_CHARS = 4096;

/**
 * A reply cut the way Paper cuts one: every 4096 UTF-16 characters, at least
 * one piece even for an empty reply. A cut can split a surrogate pair (an
 * emoji); each half is then encoded on its own and the character is lost on
 * the server side (Java writes "?", Node U+FFFD), before any client sees it.
 */
export function paperChunks(reply: string): string[] {
  const chunks: string[] = [];
  let rest = reply;
  do {
    chunks.push(rest.slice(0, PAPER_CHUNK_CHARS));
    rest = rest.slice(PAPER_CHUNK_CHARS);
  } while (rest.length > 0);
  return chunks;
}

/** paperChunks(reply), each in its own response packet. */
export function paperReply(id: number, reply: string): Buffer {
  return Buffer.concat(paperChunks(reply).map((chunk) => packet(id, TYPE_RESPONSE, chunk)));
}

/** Binds `listen` to a random port in 40000-59999, retrying on a taken one. */
export function onRandomPort<T>(listen: (port: number) => T): { port: number; value: T } {
  let lastError: unknown;
  for (let attempt = 0; attempt < 50; attempt++) {
    const port = 40000 + Math.floor(Math.random() * 20000);
    try {
      return { port, value: listen(port) };
    } catch (err) {
      lastError = err;
    }
  }
  throw lastError;
}

/** A port nothing is listening on. */
export function freePort(): number {
  const { port, value } = onRandomPort((p) =>
    Bun.listen({ hostname: "127.0.0.1", port: p, socket: { data() {} } }),
  );
  value.stop(true);
  return port;
}

export interface FakeRcon {
  port: number;
  /** Command bodies the server ran, in order. */
  commands: string[];
  /** Id and type of every request read, in order: auth, commands, markers. */
  requests: Array<{ id: number; type: number }>;
  /** Connections accepted so far. */
  connections: number;
  /** Connections the server dropped for a read it could not accept. */
  dropped: number;
  /** Connections open now. */
  open: Set<any>;
  stop(): void;
}

export interface FakeRconOptions {
  password?: string;
  /**
   * Replaces the reply to a command. Write to `socket` directly; the default
   * is one response packet holding `echo:<command>`. The server reads the
   * next request only once a returned promise settles.
   */
  onCommand?: (socket: any, id: number, body: string) => void | Promise<void>;
  /** Replaces the reply to the auth packet. */
  onAuth?: (socket: any, id: number, body: string) => void;
}

/**
 * A stand-in RCON server that reads requests the way the Minecraft dedicated
 * server does (RconClient.run): one read of up to 1460 bytes has to hold
 * exactly one packet, or the connection is closed. Requests are handled one
 * at a time, so a reply is written whole before the next request is looked
 * at, and any other packet type gets "Unknown request <type in hex>" under
 * its own id, as Paper answers the client's end-of-reply marker.
 */
export function fakeRcon(options: FakeRconOptions = {}): FakeRcon {
  const password = options.password ?? "test-password";
  const state = {
    commands: [] as string[],
    requests: [] as Array<{ id: number; type: number }>,
    connections: 0,
    dropped: 0,
    open: new Set<any>(),
  };
  // Paper's RconClient is one thread per connection: read, run, write the
  // whole reply, read again.
  let turn: Promise<unknown> = Promise.resolve();

  const { port, value: server } = onRandomPort((p) =>
    Bun.listen({
      hostname: "127.0.0.1",
      port: p,
      socket: {
        open(socket) {
          state.connections++;
          state.open.add(socket);
        },
        data(socket, data) {
          const buf = Buffer.from(data).subarray(0, 1460);
          if (buf.length < 10 || buf.readInt32LE(0) !== buf.length - 4) {
            state.dropped++;
            socket.end();
            return;
          }
          const id = buf.readInt32LE(4);
          const type = buf.readInt32LE(8);
          const body = buf.subarray(12, buf.length - 2).toString("utf-8");
          state.requests.push({ id, type });
          const handle = () => {
            if (type === TYPE_AUTH) {
              if (options.onAuth) return options.onAuth(socket, id, body);
              socket.write(packet(body === password ? id : -1, TYPE_AUTH_RESPONSE, ""));
            } else if (type === TYPE_COMMAND) {
              state.commands.push(body);
              if (options.onCommand) return options.onCommand(socket, id, body);
              socket.write(packet(id, TYPE_RESPONSE, `echo:${body}`));
            } else {
              socket.write(packet(id, TYPE_RESPONSE, `Unknown request ${(type >>> 0).toString(16)}`));
            }
          };
          turn = turn.then(handle).catch(() => {});
        },
        close(socket) {
          state.open.delete(socket);
        },
        error() {},
      },
    }),
  );

  return Object.assign(state, { port, stop: () => server.stop(true) });
}

/** Resolves to "timeout" when `promise` has not settled after `ms`. */
export function settled<T>(promise: Promise<T>, ms = 2000): Promise<{ ok: T } | { error: string } | "timeout"> {
  return Promise.race([
    promise.then(
      (ok) => ({ ok }),
      (err) => ({ error: err instanceof Error ? err.message : String(err) }),
    ),
    new Promise<"timeout">((resolve) => setTimeout(() => resolve("timeout"), ms)),
  ]);
}

export async function waitFor(check: () => boolean | Promise<boolean>, ms = 5000): Promise<boolean> {
  const deadline = Date.now() + ms;
  while (Date.now() < deadline) {
    if (await check()) return true;
    await Bun.sleep(20);
  }
  return false;
}

export const RUNTIME_DIR = resolve(import.meta.dir, "../../embedded/bun/runtime");

/** One line of latest.log. */
export function logLine(message: string, thread = "Server thread", level = "INFO"): string {
  return `[12:00:00] [${thread}/${level}]: ${message}\n`;
}

export interface Sidecar {
  /** The stand-in server directory (MC_SERVER_DIR). */
  dir: string;
  bunDir: string;
  logPath: string;
  rcon: FakeRcon;
  adminUrl: string;
  proc: ReturnType<typeof Bun.spawn>;
  output(): string;
  /** Events the probe script saw, in order, without timestamps. */
  events(): Array<Record<string, unknown>>;
  appendLog(text: string | Uint8Array): void;
  /** Sends SIGTERM, waits for the exit, and returns the exit code. */
  stop(): Promise<number | null>;
  cleanup(): void;
}

/**
 * Runs the real runtime/index.ts the way start.sh does, from a copy in a
 * temporary server directory, against a fake RCON server. A probe script
 * prints every event, and `events()` reads them back.
 */
export async function startSidecar(options: { log?: string; env?: Record<string, string> } = {}): Promise<Sidecar> {
  const dir = mkdtempSync(join(tmpdir(), "mcd-sidecar-"));
  const bunDir = join(dir, "bun-scripts");
  mkdirSync(join(bunDir, "scripts"), { recursive: true });
  mkdirSync(join(dir, "logs"));
  cpSync(RUNTIME_DIR, join(bunDir, "runtime"), { recursive: true });
  writeFileSync(
    join(bunDir, "scripts", "probe.ts"),
    `declare const mc: any;
for (const name of ["playerJoin", "playerLeave", "chat", "playerDeath", "playerAdvancement", "serverStart", "serverStop", "rconReady"]) {
  mc.on(name, (e: any) => console.log("EVENT " + JSON.stringify({ event: name, ...e, timestamp: undefined })));
}
`,
  );
  const logPath = join(dir, "logs", "latest.log");
  writeFileSync(logPath, options.log ?? "");

  const rcon = fakeRcon();
  const adminPort = freePort();
  const proc = Bun.spawn([process.execPath, "run", "runtime/index.ts"], {
    cwd: bunDir,
    // Every port is set: the defaults are a real server's.
    env: {
      PATH: process.env.PATH ?? "",
      HOME: dir,
      MC_SERVER_DIR: dir,
      RCON_HOST: "127.0.0.1",
      RCON_PORT: String(rcon.port),
      RCON_PASSWORD: "test-password",
      MC_ADMIN_HOST: "127.0.0.1",
      MC_ADMIN_PORT: String(adminPort),
      WEBHOOK_HOST: "127.0.0.1",
      WEBHOOK_PORT: String(freePort()),
      ...options.env,
    },
    stdout: "pipe",
    stderr: "pipe",
  });

  let output = "";
  const collect = async (stream: ReadableStream<Uint8Array>) => {
    const decoder = new TextDecoder();
    for await (const chunk of stream) output += decoder.decode(chunk, { stream: true });
  };
  void collect(proc.stdout as ReadableStream<Uint8Array>);
  void collect(proc.stderr as ReadableStream<Uint8Array>);

  const sidecar: Sidecar = {
    dir,
    bunDir,
    logPath,
    rcon,
    adminUrl: `http://127.0.0.1:${adminPort}`,
    proc,
    output: () => output,
    events: () =>
      output
        .split("\n")
        .filter((line) => line.startsWith("EVENT "))
        .map((line) => JSON.parse(line.slice("EVENT ".length))),
    appendLog: (text) => appendFileSync(logPath, text),
    async stop() {
      proc.kill("SIGTERM");
      return await proc.exited;
    },
    cleanup() {
      proc.kill("SIGKILL");
      rcon.stop();
      rmSync(dir, { recursive: true, force: true });
    },
  };

  // The log is tailed from its end: wait until the tail has started, or
  // lines appended now would be skipped.
  if (!(await waitFor(() => output.includes("Scripting sidecar ready")))) {
    sidecar.cleanup();
    throw new Error(`sidecar did not start:\n${output}`);
  }
  await Bun.sleep(300);
  return sidecar;
}
