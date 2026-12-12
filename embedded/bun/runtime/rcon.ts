// RCON protocol client using Bun native TCP sockets.
// Implements the Source RCON protocol: https://developer.valvesoftware.com/wiki/Source_RCON_Protocol

import type { Socket } from "bun";

const PACKET_TYPE_AUTH = 3;
const PACKET_TYPE_AUTH_RESPONSE = 2;
const PACKET_TYPE_COMMAND = 2;
const PACKET_TYPE_RESPONSE = 0;

// The dedicated server reads a request into a 1460-byte buffer, so a command
// body can be at most 1446 bytes. A longer one makes the server drop the
// connection.
const MAX_COMMAND_BYTES = 1446;

// The server sends at most 4096 characters per packet. Anything far beyond
// that is not an RCON packet, and must not be waited for or buffered.
const MAX_PACKET_SIZE = 1024 * 1024;
// 4 (id) + 4 (type) + 2 (null terminators): the smallest valid size field.
const MIN_PACKET_SIZE = 10;

export interface RconTimeouts {
  /** How long connect() waits for the server to answer the password. */
  authMs: number;
  /** How long a command that was sent waits for its response. */
  commandMs: number;
}

const DEFAULT_TIMEOUTS: RconTimeouts = { authMs: 10_000, commandMs: 30_000 };

interface Request {
  id: number;
  auth: boolean;
  packet: Buffer;
  resolve: (value: string) => void;
  reject: (reason: Error) => void;
  timer: ReturnType<typeof setTimeout> | null;
}

export class RconClient {
  private socket: Socket | null = null;
  private requestId = 0;
  // The server handles one request per read and drops the connection when a
  // read holds more than one packet, so requests are sent one at a time: the
  // next leaves when the one in flight has its response.
  private queue: Request[] = [];
  private inFlight: Request | null = null;
  private authenticated = false;
  private buffer = Buffer.alloc(0);

  constructor(
    private host: string,
    private port: number,
    private password: string,
    private timeouts: RconTimeouts = DEFAULT_TIMEOUTS,
  ) {}

  async connect(): Promise<void> {
    return new Promise<void>((resolve, reject) => {
      const self = this;

      Bun.connect({
        hostname: self.host,
        port: self.port,
        socket: {
          open(socket) {
            self.socket = socket;
            // Bytes left over from an earlier connection are not part of
            // this one.
            self.buffer = Buffer.alloc(0);
            const id = self.nextId();
            const request: Request = {
              id,
              auth: true,
              packet: self.encodePacket(id, PACKET_TYPE_AUTH, self.password),
              resolve: () => {
                self.authenticated = true;
                resolve();
              },
              reject,
              // A peer that accepts the connection and never answers would
              // otherwise leave connect() pending for good.
              timer: setTimeout(() => {
                self.drop(socket, new Error("RCON authentication timed out"));
              }, self.timeouts.authMs),
            };
            self.inFlight = request;
            socket.write(request.packet);
          },
          data(socket, data) {
            if (self.socket !== socket) return;
            self.buffer = Buffer.concat([self.buffer, Buffer.from(data)]);
            self.processBuffer(socket);
          },
          error(socket, error) {
            reject(error);
          },
          connectError(socket, error) {
            reject(error);
          },
          close(socket) {
            self.drop(socket, new Error("RCON connection closed"));
          },
        },
        // A refused or timed-out connection rejects this promise. Left
        // unhandled, that rejection ends the whole sidecar.
      }).catch(reject);
    });
  }

  async command(cmd: string): Promise<string> {
    if (!this.socket || !this.authenticated) {
      throw new Error("RCON not connected");
    }
    const bytes = Buffer.byteLength(cmd, "utf-8");
    if (bytes > MAX_COMMAND_BYTES) {
      throw new Error(`RCON command too long (${bytes} bytes, the server accepts ${MAX_COMMAND_BYTES})`);
    }

    return new Promise<string>((resolve, reject) => {
      const id = this.nextId();
      this.queue.push({
        id,
        auth: false,
        packet: this.encodePacket(id, PACKET_TYPE_COMMAND, cmd),
        resolve,
        reject,
        timer: null,
      });
      this.sendNext();
    });
  }

  disconnect(): void {
    if (this.socket) {
      this.drop(this.socket, new Error("RCON disconnected"));
    }
    this.authenticated = false;
  }

  get isConnected(): boolean {
    return this.authenticated && this.socket !== null;
  }

  private nextId(): number {
    return ++this.requestId;
  }

  private sendNext(): void {
    if (this.inFlight || !this.socket) return;
    const request = this.queue.shift();
    if (!request) return;
    this.inFlight = request;
    request.timer = setTimeout(() => this.expire(request), this.timeouts.commandMs);
    this.socket.write(request.packet);
  }

  /** Settles the request in flight and sends the one behind it. */
  private finish(request: Request, settle: () => void): void {
    if (request.timer) clearTimeout(request.timer);
    if (this.inFlight === request) this.inFlight = null;
    settle();
    this.sendNext();
  }

  /**
   * The server did not answer `request` in time. The requests queued behind
   * it have waited as long, so they are rejected with it instead of piling
   * up behind a server that has stopped answering. The connection stays:
   * requests made from now on are sent.
   */
  private expire(request: Request): void {
    if (this.inFlight !== request) return;
    const error = new Error("RCON command timed out");
    const behind = this.queue;
    this.queue = [];
    this.finish(request, () => request.reject(error));
    for (const queued of behind) {
      queued.reject(error);
    }
  }

  /**
   * Ends the connection on `socket` and rejects every request waiting on
   * it. Does nothing when `socket` is no longer the current connection: its
   * requests were already rejected, and the ones waiting now belong to the
   * connection that replaced it.
   */
  private drop(socket: Socket, error: Error): void {
    if (this.socket !== socket) return;
    this.socket = null;
    this.authenticated = false;
    this.buffer = Buffer.alloc(0);

    const waiting = this.inFlight ? [this.inFlight, ...this.queue] : this.queue;
    this.inFlight = null;
    this.queue = [];
    for (const request of waiting) {
      if (request.timer) clearTimeout(request.timer);
      request.reject(error);
    }
    socket.end();
  }

  private encodePacket(id: number, type: number, body: string): Buffer {
    const bodyBuf = Buffer.from(body, "utf-8");
    // Packet: 4 (size) + 4 (id) + 4 (type) + body + 2 (null terminators)
    const size = 4 + 4 + bodyBuf.length + 2;
    const packet = Buffer.alloc(4 + size);
    packet.writeInt32LE(size, 0);
    packet.writeInt32LE(id, 4);
    packet.writeInt32LE(type, 8);
    bodyBuf.copy(packet, 12);
    // Two null bytes at the end (body terminator + packet terminator)
    packet[12 + bodyBuf.length] = 0;
    packet[13 + bodyBuf.length] = 0;
    return packet;
  }

  private processBuffer(socket: Socket): void {
    while (this.socket === socket && this.buffer.length >= 4) {
      const size = this.buffer.readInt32LE(0);
      // A size below the minimum would move the read position backwards or
      // not at all, and this loop would never end. One far above what the
      // server sends would be waited for indefinitely. Either way the stream
      // can no longer be followed.
      if (size < MIN_PACKET_SIZE || size > MAX_PACKET_SIZE) {
        this.drop(socket, new Error(`RCON protocol error: packet size ${size}`));
        return;
      }
      const totalPacketSize = 4 + size;

      if (this.buffer.length < totalPacketSize) break;

      const id = this.buffer.readInt32LE(4);
      const type = this.buffer.readInt32LE(8);
      const body = this.buffer.subarray(12, 12 + size - 10).toString("utf-8");

      this.buffer = this.buffer.subarray(totalPacketSize);

      const request = this.inFlight;
      if (!request) continue;

      // Auth response: the request's own id on success, -1 on failure.
      if (request.auth) {
        if (type !== PACKET_TYPE_AUTH_RESPONSE) continue;
        if (id === -1) {
          // The server keeps the connection open after a wrong password.
          // Close it: connect() opens a new one for the next attempt.
          this.drop(socket, new Error("RCON authentication failed"));
          return;
        }
        this.finish(request, () => request.resolve(body));
        continue;
      }

      // Command response
      if (type === PACKET_TYPE_RESPONSE && id === request.id) {
        this.finish(request, () => request.resolve(body));
      }
    }
  }
}
