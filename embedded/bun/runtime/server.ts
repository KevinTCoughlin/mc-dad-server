// McServer — central API object exposed as the global `mc` object.

import { EventBus } from "./events";
import { RconClient } from "./rcon";
import { LogParser } from "./log-parser";
import { PlayerTracker } from "./players";
import { Scheduler } from "./scheduler";
import { WebhookServer } from "./webhooks";
import { CommandFilter } from "./command-filter";
import { RateLimiter } from "./rate-limiter";
import type { McEventMap, McEventName } from "./types";

/**
 * A number from the environment. A value that is not a number (a typo, or an
 * empty `NAME=` line in .env) falls back to the default: passed on as NaN it
 * makes the rate limiter refuse every command.
 */
function envNumber(name: string, fallback: number): number {
  const raw = process.env[name];
  if (raw === undefined) return fallback;
  // A whole number of at least 1. Zero, a negative number or a fraction
  // below 1 would let no command through, as silently as NaN did.
  const value = /^\d+$/.test(raw.trim()) ? Number(raw) : NaN;
  if (!(value >= 1)) {
    console.warn(`[mc-scripts] ${name}="${raw}" is not a whole number of 1 or more, using ${fallback}`);
    return fallback;
  }
  return value;
}

const RCON_RECONNECT_WAIT_MS = 1000;
// A server that accepts the password and then closes the connection would
// otherwise be connected to once a second for ever. Each drop that follows
// a short-lived connection doubles the wait, up to this limit; a connection
// that lasts RCON_STABLE_MS starts over at RCON_RECONNECT_WAIT_MS.
const RCON_RECONNECT_MAX_WAIT_MS = 60_000;
const RCON_STABLE_MS = 30_000;
// See RconClient.command().
const NOT_A_COMMAND = /[\0\r\n]/;

export class McServer {
  readonly events = new EventBus();
  readonly players: PlayerTracker;
  readonly scheduler = new Scheduler();
  readonly webhooks = new WebhookServer();
  readonly logParser: LogParser;
  readonly commandFilter = new CommandFilter();

  private rcon: RconClient;
  private rconHost: string;
  private rconPort: number;
  private rconPassword: string;
  private rateLimiter: RateLimiter;
  private rconConnecting: Promise<boolean> | null = null;
  // The log said the server is stopping: its RCON connection is about to
  // close, and that is not a reason to connect again.
  private serverStopping = false;
  private closed = false;
  private rconUpSince = 0;
  private rconReconnectWaitMs = RCON_RECONNECT_WAIT_MS;

  constructor(rconHost: string, rconPort: number, rconPassword: string) {
    this.rconHost = rconHost;
    this.rconPort = rconPort;
    this.rconPassword = rconPassword;
    this.rcon = new RconClient(rconHost, rconPort, rconPassword);
    this.rcon.onDrop = (error) => void this.reconnectRcon(error);
    this.events.on("serverStop", () => {
      this.serverStopping = true;
    });
    this.events.on("serverStart", () => {
      this.serverStopping = false;
    });
    this.players = new PlayerTracker(this.events);
    this.logParser = new LogParser(this.events);

    const rateLimit = envNumber("RCON_RATE_LIMIT", 20);
    const rateBurst = envNumber("RCON_RATE_BURST", 40);
    this.rateLimiter = new RateLimiter(rateLimit, rateBurst);

    console.log(`[mc-scripts] Command filter active, blocking: ${this.commandFilter.blockedCommands.join(", ") || "(none)"}`);
  }

  // --- Event API ---

  on<K extends McEventName>(event: K, handler: (e: McEventMap[K]) => void | Promise<void>): void {
    this.events.on(event, handler);
  }

  // --- RCON API ---

  /**
   * Connect to the Minecraft RCON server with retries. Does nothing when
   * already connected, and joins a run of retries that is still going.
   */
  connectRcon(maxRetries = 30, delayMs = 2000): Promise<boolean> {
    if (this.rcon.isConnected) return Promise.resolve(true);
    this.rconConnecting ??= this.retryRcon(maxRetries, delayMs).finally(() => {
      this.rconConnecting = null;
    });
    return this.rconConnecting;
  }

  /**
   * The RCON connection was lost while the server goes on running: it closed
   * the connection, or stopped answering. Without this the sidecar had no
   * RCON until the server's next start. The wait gives the log tail time to
   * read "Stopping server" when the cause is a shutdown.
   */
  private async reconnectRcon(error: Error): Promise<void> {
    if (Date.now() - this.rconUpSince >= RCON_STABLE_MS) {
      this.rconReconnectWaitMs = RCON_RECONNECT_WAIT_MS;
    }
    const waitMs = this.rconReconnectWaitMs;
    this.rconReconnectWaitMs = Math.min(waitMs * 2, RCON_RECONNECT_MAX_WAIT_MS);
    await Bun.sleep(waitMs);
    if (this.serverStopping || this.closed) return;
    console.warn(`[mc-scripts] RCON connection lost (${error.message}), connecting again...`);
    await this.connectRcon(5, 2000);
  }

  private async retryRcon(maxRetries: number, delayMs: number): Promise<boolean> {
    for (let i = 1; i <= maxRetries; i++) {
      if (this.closed) return false;
      try {
        await this.rcon.connect();
        this.rconUpSince = Date.now();
        console.log("[mc-scripts] RCON connected");
        this.events.emit("rconReady", { timestamp: new Date() });
        return true;
      } catch (err) {
        if (i < maxRetries) {
          const reason = err instanceof Error ? err.message : String(err);
          console.log(`[mc-scripts] RCON connection attempt ${i}/${maxRetries} failed (${reason}), retrying in ${delayMs / 1000}s...`);
          await Bun.sleep(delayMs);
        }
      }
    }
    console.warn("[mc-scripts] RCON connection failed after all retries — running without RCON");
    return false;
  }

  /** Send a raw RCON command. */
  async command(cmd: string): Promise<string> {
    if (!this.rcon.isConnected) {
      console.warn(`[mc-scripts] RCON not connected, cannot run: ${cmd}`);
      return "";
    }
    if (NOT_A_COMMAND.test(cmd)) {
      console.warn("[mc-scripts] Refused an RCON command that contains a NUL or a line break");
      return "";
    }
    if (!this.commandFilter.isAllowed(cmd)) {
      return "";
    }
    if (!this.rateLimiter.tryAcquire()) {
      console.warn(`[mc-scripts] Rate limited, dropping command: ${cmd}`);
      return "";
    }
    return this.rcon.command(cmd);
  }

  /** Whether the RCON connection is up right now. */
  get rconConnected(): boolean {
    return this.rcon.isConnected;
  }

  /**
   * Send a command for the server operator: the admin dashboard's buttons.
   * The blocklist keeps scripts away from commands like `stop` and
   * `whitelist`, which are the very ones the dashboard exists to send, so it
   * is not applied here. Unlike command(), this throws when the command
   * cannot be sent, so the dashboard can say so.
   */
  async operatorCommand(cmd: string): Promise<string> {
    if (!this.rcon.isConnected) {
      throw new Error("RCON not connected");
    }
    return this.rcon.command(cmd);
  }

  /** Broadcast a message to all players. */
  async say(message: string): Promise<string> {
    return this.command(`say ${message}`);
  }

  /** Kick a player with an optional reason. */
  async kick(player: string, reason = ""): Promise<string> {
    const cmd = reason ? `kick ${player} ${reason}` : `kick ${player}`;
    return this.command(cmd);
  }

  /** Teleport a player to coordinates. */
  async tp(player: string, x: number, y: number, z: number): Promise<string> {
    return this.command(`tp ${player} ${x} ${y} ${z}`);
  }

  // --- Lifecycle ---

  /** Graceful shutdown. */
  shutdown(): void {
    console.log("[mc-scripts] Shutting down...");
    this.closed = true;
    this.scheduler.cancelAll();
    this.webhooks.stop();
    this.rcon.disconnect();
  }
}
