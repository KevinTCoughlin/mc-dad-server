// Test helpers for the Bun sidecar. Everything here listens on 127.0.0.1 and
// a random high port: the tests must never reach a real server's RCON port.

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
   * is one response packet holding `echo:<command>`.
   */
  onCommand?: (socket: any, id: number, body: string) => void;
  /** Replaces the reply to the auth packet. */
  onAuth?: (socket: any, id: number, body: string) => void;
}

/**
 * A stand-in RCON server that reads requests the way the Minecraft dedicated
 * server does (RconClient.run): one read of up to 1460 bytes has to hold
 * exactly one packet, or the connection is closed.
 */
export function fakeRcon(options: FakeRconOptions = {}): FakeRcon {
  const password = options.password ?? "test-password";
  const state = { commands: [] as string[], connections: 0, dropped: 0, open: new Set<any>() };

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
          if (type === TYPE_AUTH) {
            if (options.onAuth) return options.onAuth(socket, id, body);
            socket.write(packet(body === password ? id : -1, TYPE_AUTH_RESPONSE, ""));
          } else if (type === TYPE_COMMAND) {
            state.commands.push(body);
            if (options.onCommand) return options.onCommand(socket, id, body);
            socket.write(packet(id, TYPE_RESPONSE, `echo:${body}`));
          }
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
