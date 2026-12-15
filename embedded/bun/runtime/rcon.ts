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

// The server sends at most 4096 characters per packet, and splits a longer
// reply over several packets. Anything far beyond that is not an RCON
// packet, and must not be waited for or buffered.
const MAX_PACKET_SIZE = 1024 * 1024;

// Request ids are positive int32s: the server answers a wrong password with
// id -1, and the id field is 32 bits. The counter wraps from the largest back
// to 1.
const MAX_REQUEST_ID = 0x7fffffff;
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
  /** Response bodies received so far, joined when the marker comes back. */
  parts: Buffer[];
  /** Id of the marker sent after the first part; null until then. */
  markerId: number | null;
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
  // Counts connect() and disconnect() calls. A socket that opens for a call
  // that is no longer the latest one is closed again.
  private attempt = 0;

  /**
   * Called when a connection that was up is lost: the server closed it, a
   * command timed out, or the stream could not be followed. Not called for
   * disconnect(), nor for a connection that never got past the password.
   */
  onDrop: ((error: Error) => void) | null = null;

  constructor(
    private host: string,
    private port: number,
    private password: string,
    private timeouts: RconTimeouts = DEFAULT_TIMEOUTS,
  ) {}

  async connect(): Promise<void> {
    return new Promise<void>((resolve, reject) => {
      const self = this;
      const attempt = ++this.attempt;

      Bun.connect({
        hostname: self.host,
        port: self.port,
        socket: {
          open(socket) {
            // disconnect() or another connect() was called while this one
            // was on its way. Without this check the client would come up
            // connected after a disconnect, or two connections would share
            // one set of requests.
            if (attempt !== self.attempt) {
              socket.end();
              reject(new Error("RCON connection attempt was replaced"));
              return;
            }
            if (self.socket) {
              self.drop(self.socket, new Error("RCON reconnecting"), true);
            }
            self.socket = socket;
            // Bytes left over from an earlier connection are not part of
            // this one.
            self.buffer = Buffer.alloc(0);
            const id = self.nextId();
            const request: Request = {
              id,
              auth: true,
              packet: self.encodePacket(id, PACKET_TYPE_AUTH, self.password),
              parts: [],
              markerId: null,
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
    // The server reads a command up to its first NUL, so what runs would not
    // be what the caller, or a blocklist, looked at. A line break cannot be
    // part of a command either, and writes a second line to the server log.
    if (/[\0\r\n]/.test(cmd)) {
      throw new Error("RCON command contains a NUL or a line break");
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
        parts: [],
        markerId: null,
        resolve,
        reject,
        timer: null,
      });
      this.sendNext();
    });
  }

  disconnect(): void {
    this.attempt++;
    if (this.socket) {
      this.drop(this.socket, new Error("RCON disconnected"), true);
    }
    this.authenticated = false;
  }

  get isConnected(): boolean {
    return this.authenticated && this.socket !== null;
  }

  /**
   * The next request id, from 1 to MAX_REQUEST_ID and round again. An id is
   * not handed out again until 2^31 - 1 others have been, far more than are
   * ever waiting at once, so a marker's id never matches a command's.
   */
  private nextId(): number {
    this.requestId = this.requestId >= MAX_REQUEST_ID ? 1 : this.requestId + 1;
    return this.requestId;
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
   * The server did not answer `request` in time. It has not read the request
   * yet, or is still working on it, and it closes a connection on which a
   * second request arrives in the same read. So nothing more can be sent on
   * this connection safely: it is closed, and the requests queued behind,
   * which have waited as long, are rejected with this one. onDrop tells the
   * owner, who can connect again.
   */
  private expire(request: Request): void {
    if (this.inFlight !== request || !this.socket) return;
    this.drop(this.socket, new Error("RCON command timed out"));
  }

  /**
   * Ends the connection on `socket` and rejects every request waiting on
   * it. Does nothing when `socket` is no longer the current connection: its
   * requests were already rejected, and the ones waiting now belong to the
   * connection that replaced it. `quiet` is for a drop the owner asked for.
   */
  private drop(socket: Socket, error: Error, quiet = false): void {
    if (this.socket !== socket) return;
    const wasUp = this.authenticated;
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
    if (wasUp && !quiet) this.onDrop?.(error);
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
      const body = this.buffer.subarray(12, 12 + size - 10);

      this.buffer = this.buffer.subarray(totalPacketSize);

      const request = this.inFlight;
      if (!request) continue;

      // Auth response: the request's own id on success, -1 on failure.
      if (request.auth) {
        if (type !== PACKET_TYPE_AUTH_RESPONSE) continue;
        if (id !== -1 && id !== request.id) continue;
        if (id === -1) {
          // The server keeps the connection open after a wrong password.
          // Close it: connect() opens a new one for the next attempt.
          this.drop(socket, new Error("RCON authentication failed"));
          return;
        }
        this.finish(request, () => request.resolve(body.toString("utf-8")));
        continue;
      }

      if (type !== PACKET_TYPE_RESPONSE) continue;

      // A reply longer than 4096 characters comes in several packets, and
      // nothing marks the last one: the last can be exactly 4096 characters
      // too. The server handles one request at a time and writes every packet
      // of a reply before it reads the next request. So after the first
      // packet, the client sends a marker: a SERVERDATA_RESPONSE_VALUE
      // packet, which the server answers with "Unknown request 0" under the
      // marker's id. Everything before that answer is the reply. The marker
      // goes out only once the first packet is here: written right behind
      // the command it could arrive in the same read, and the server closes
      // the connection for that.
      if (id === request.id) {
        request.parts.push(body);
        if (request.markerId === null) {
          request.markerId = this.nextId();
          socket.write(this.encodePacket(request.markerId, PACKET_TYPE_RESPONSE, ""));
        }
        continue;
      }
      if (id === request.markerId) {
        // Joined as bytes and decoded once. Paper cuts a reply between UTF-16
        // characters, so each packet is whole UTF-8, but a server that cut
        // inside a character would get it back whole this way too.
        const reply = Buffer.concat(request.parts).toString("utf-8");
        this.finish(request, () => request.resolve(reply));
      }
    }
  }
}
