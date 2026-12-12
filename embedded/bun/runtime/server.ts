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
  const value = parseInt(raw, 10);
  if (Number.isNaN(value)) {
    console.warn(`[mc-scripts] ${name}="${raw}" is not a number, using ${fallback}`);
    return fallback;
  }
  return value;
}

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

  constructor(rconHost: string, rconPort: number, rconPassword: string) {
    this.rconHost = rconHost;
    this.rconPort = rconPort;
    this.rconPassword = rconPassword;
    this.rcon = new RconClient(rconHost, rconPort, rconPassword);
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

  private async retryRcon(maxRetries: number, delayMs: number): Promise<boolean> {
    for (let i = 1; i <= maxRetries; i++) {
      try {
        await this.rcon.connect();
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
    this.scheduler.cancelAll();
    this.webhooks.stop();
    this.rcon.disconnect();
  }
}
