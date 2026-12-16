import type { McServer } from "./server";
import { StatsStore } from "./stats";
import { readFileSync } from "node:fs";
import { isAbsolute, join, resolve } from "node:path";

interface AdminActionRequest {
  action: "start" | "stop" | "say" | "whitelist";
  message?: string;
  player?: string;
  mode?: "on" | "off" | "list" | "reload" | "add" | "remove";
}

interface SseClient {
  send: (event: string, payload: unknown) => void;
  close: () => void;
}

const INVALID_MESSAGE_CHARS = /[\n\r\0]/;
const WHITELIST_MODES = new Set(["on", "off", "list", "reload", "add", "remove"]);
// The dashboard posts a few dozen bytes. Bun's default limit is 128 MB, and
// reading a body that size under start.sh's memory limit aborts the sidecar.
const MAX_BODY_BYTES = 64 * 1024;
const ALLOWED_START_COMMANDS = new Set(["./start.sh", "start.sh", "mc-dad-server", "mc-dad-server.exe"]);

// A Java player name: what Mojang accounts allow.
const JAVA_NAME = /^[A-Za-z0-9_]{3,16}$/;
// What follows Floodgate's prefix in a Bedrock player's name: an Xbox
// gamertag, which holds letters, digits and spaces. Floodgate writes each
// space as "_" in the Java name, and a gamertag has no "_" of its own, so a
// "_" typed in the dashboard is read back as a space.
const BEDROCK_GAMERTAG = /^[A-Za-z0-9](?:[A-Za-z0-9 ]*[A-Za-z0-9])?$/;
// Floodgate's default `username-prefix`.
const DEFAULT_FLOODGATE_PREFIX = ".";
// A prefix the dashboard can put in a command: printable ASCII without a
// space (an argument ends there), `"` or `\` (the name may be quoted), and
// no leading `@`, which would make the name a target selector. Floodgate
// itself replaces a prefix of 16 or more characters with ".".
const SAFE_FLOODGATE_PREFIX = /^(?!@)[!#-\[\]-~]{1,15}$/;

/**
 * The prefix Floodgate puts in front of Bedrock players' names, or null when
 * the dashboard cannot tell Bedrock names apart (an empty prefix) or cannot
 * send one safely. MC_FLOODGATE_PREFIX wins; otherwise `username-prefix` in
 * the server's plugins/floodgate/config.yml; otherwise Floodgate's default.
 */
export function floodgatePrefix(serverDir: string, env: Record<string, string | undefined> = process.env): string | null {
  let prefix = DEFAULT_FLOODGATE_PREFIX;
  let source = "the default";
  const fromEnv = env.MC_FLOODGATE_PREFIX;
  if (fromEnv !== undefined && fromEnv.trim() !== "") {
    prefix = fromEnv.trim();
    source = "MC_FLOODGATE_PREFIX";
  } else if (serverDir) {
    const file = join(serverDir, "plugins", "floodgate", "config.yml");
    let text: string | null = null;
    try {
      text = readFileSync(file, "utf-8");
    } catch {
      // No Floodgate here (or the server runs in a container): the default.
    }
    const configured = text === null ? null : yamlString(text, "username-prefix");
    if (configured !== null) {
      prefix = configured;
      source = file;
    }
  }
  if (prefix.length >= 16) prefix = DEFAULT_FLOODGATE_PREFIX;
  if (prefix === "") return null;
  if (!SAFE_FLOODGATE_PREFIX.test(prefix)) {
    console.warn(
      `[mc-admin] Floodgate prefix ${JSON.stringify(prefix)} from ${source} cannot be used in a command; ` +
        `the dashboard whitelists Java names only`,
    );
    return null;
  }
  return prefix;
}

/** A top-level `key: value` string from YAML, quoted or not, or null. */
function yamlString(text: string, key: string): string | null {
  const line = text.split(/\r?\n/).find((l) => l.startsWith(`${key}:`));
  if (line === undefined) return null;
  const raw = line.slice(key.length + 1).trim();
  const double = /^"([^"\\]*)"\s*(?:#.*)?$/.exec(raw);
  if (double) return double[1];
  const single = /^'([^']*)'\s*(?:#.*)?$/.exec(raw);
  if (single) return single[1];
  const plain = /^([^\s"'#][^#]*?)?\s*(?:#.*)?$/.exec(raw);
  return plain ? (plain[1] ?? "") : null;
}

/**
 * The whitelist command for a player name typed into the dashboard, or ""
 * when the name is neither a Java name nor a Bedrock one. A Bedrock name
 * (the Floodgate prefix, then a gamertag) goes to Floodgate's `fwhitelist`,
 * which finds the player's Xbox account: `whitelist` looks a name up among
 * Java accounts and does not find a Bedrock player who has not joined yet.
 * Nothing but the prefix, letters, digits, `_` and spaces reaches the
 * command, so no line break, NUL, `§` or selector can.
 */
export function whitelistCommand(mode: "add" | "remove", player: string, prefix: string | null): string {
  if (prefix !== null && player.startsWith(prefix)) {
    const gamertag = player.slice(prefix.length).replaceAll("_", " ");
    if (!BEDROCK_GAMERTAG.test(gamertag)) return "";
    const name = prefix + gamertag;
    // Floodgate takes a name of at most 16 characters, prefix included, and
    // reads anything longer as a UUID.
    if (name.length > 16) return "";
    return `fwhitelist ${mode} ${gamertag.includes(" ") ? `"${name}"` : name}`;
  }
  if (!JAVA_NAME.test(player)) return "";
  return `whitelist ${mode} ${player}`;
}

const DEFAULT_ADMIN_HOST = "127.0.0.1";
const DEFAULT_ADMIN_PORT = 8080;

/**
 * The dashboard's bind address. An empty MC_ADMIN_HOST (a `MC_ADMIN_HOST=`
 * line in bun-scripts/.env, or an empty variable in the service environment)
 * means the default: Bun.serve binds an empty hostname to every interface,
 * and the dashboard has no login, so anyone on the network could stop the
 * server or edit the whitelist.
 */
function adminHost(): string {
  const raw = (process.env.MC_ADMIN_HOST ?? "").trim();
  return raw === "" ? DEFAULT_ADMIN_HOST : raw;
}

/**
 * The dashboard's port. Anything but a whole number from 1 to 65535 (an
 * empty `MC_ADMIN_PORT=` line, a typo) means the default: Bun.serve refuses
 * NaN and the sidecar would run without its dashboard.
 */
function adminPort(): number {
  const raw = process.env.MC_ADMIN_PORT;
  if (raw === undefined || raw.trim() === "") return DEFAULT_ADMIN_PORT;
  const value = /^\d+$/.test(raw.trim()) ? Number(raw.trim()) : NaN;
  if (!(value >= 1 && value <= 65535)) {
    console.warn(`[mc-admin] MC_ADMIN_PORT="${raw}" is not a port from 1 to 65535, using ${DEFAULT_ADMIN_PORT}`);
    return DEFAULT_ADMIN_PORT;
  }
  return value;
}

/**
 * The host names the dashboard answers to, besides IP addresses and
 * localhost: the bind address when it is a name, and the names in
 * MC_ADMIN_ALLOWED_HOSTS (a reverse proxy that passes its own Host on, a
 * name on the LAN or tailnet).
 */
function allowedHostNames(host: string): Set<string> {
  const names = (process.env.MC_ADMIN_ALLOWED_HOSTS ?? "").split(",").concat(host);
  return new Set(names.map((name) => name.trim().toLowerCase().replace(/\.$/, "")).filter((name) => name !== ""));
}

export class AdminControlPlane {
  private readonly host = adminHost();
  private readonly port = adminPort();
  private readonly allowedHosts = allowedHostNames(this.host);
  private readonly floodgatePrefix: string | null;
  private readonly logBuffer: string[] = [];
  private readonly maxLogLines = 400;
  private readonly clients = new Set<SseClient>();
  private serverRunning = false;
  private started = false;
  private server: ReturnType<typeof Bun.serve> | null = null;

  constructor(
    private readonly mc: McServer,
    private readonly stats: StatsStore,
    serverDir: string = process.env.MC_SERVER_DIR ?? "",
  ) {
    this.floodgatePrefix = floodgatePrefix(serverDir);
    this.wireEvents();
  }

  start(): void {
    if (this.started) {
      return;
    }

    try {
      this.server = Bun.serve({
        hostname: this.host,
        port: this.port,
        maxRequestBodySize: MAX_BODY_BYTES,
        fetch: (req) => this.handleRequest(req),
      });
      this.started = true;
      console.log(`[mc-admin] Dashboard running at http://${this.host}:${this.port}`);
    } catch (error) {
      // Usually the port is taken. The dashboard is one part of the sidecar:
      // scripts, stats and the log tail still run without it, so do not
      // take them down with it.
      this.server = null;
      const reason = error instanceof Error ? error.message : String(error);
      console.error(
        `[mc-admin] Dashboard could not listen on http://${this.host}:${this.port} (${reason}). ` +
          `Set MC_ADMIN_PORT in bun-scripts/.env to use another port. Running without the dashboard.`,
      );
    }
  }

  recordLog(line: string): void {
    if (!line.trim()) {
      return;
    }
    this.logBuffer.push(line);
    if (this.logBuffer.length > this.maxLogLines) {
      this.logBuffer.shift();
    }
    this.broadcast("log", { line, timestamp: new Date().toISOString() });
  }

  stop(): void {
    for (const client of this.clients) {
      client.close();
    }
    this.clients.clear();
    this.server?.stop();
    this.server = null;
    this.started = false;
    this.stats.close();
  }

  private wireEvents(): void {
    this.mc.on("serverStart", (e) => {
      this.serverRunning = true;
      this.stats.recordServerStart(e.timestamp);
      this.broadcastStatus();
    });
    this.mc.on("serverStop", (e) => {
      this.serverRunning = false;
      this.stats.recordServerStop(e.timestamp);
      this.broadcastStatus();
    });
    this.mc.on("rconReady", () => {
      this.serverRunning = true;
      this.broadcastStatus();
    });
    this.mc.on("playerJoin", (e) => {
      this.stats.recordPlayerJoin(e.player, e.timestamp);
      this.broadcastStatus();
    });
    this.mc.on("playerLeave", (e) => {
      this.stats.recordPlayerLeave(e.player, e.timestamp);
      this.broadcastStatus();
    });
  }

  private async handleRequest(req: Request): Promise<Response> {
    if (!this.isAllowedHost(req)) {
      return this.jsonResponse({ ok: false, error: "host not allowed (see MC_ADMIN_ALLOWED_HOSTS)" }, 403);
    }

    const url = new URL(req.url);

    if (req.method === "GET" && (url.pathname === "/" || url.pathname === "/dashboard")) {
      return new Response(this.dashboardHtml(), {
        headers: {
          "Content-Type": "text/html; charset=utf-8",
          // A page on another site could show the dashboard in a frame
          // and have the operator click Stop through it.
          "Content-Security-Policy": "frame-ancestors 'none'",
          "X-Frame-Options": "DENY",
        },
      });
    }

    if (req.method === "GET" && url.pathname === "/api/status") {
      return this.jsonResponse(this.statusPayload());
    }

    if (req.method === "GET" && url.pathname === "/api/logs/stream") {
      return this.sseResponse();
    }

    if (req.method === "POST" && url.pathname === "/api/rcon") {
      if (this.isCrossOrigin(req)) {
        return this.jsonResponse({ ok: false, error: "cross-origin request refused" }, 403);
      }
      return this.handleAction(req);
    }

    if (req.method === "GET" && url.pathname === "/healthz") {
      return this.jsonResponse({ ok: true });
    }

    return new Response("Not found", { status: 404 });
  }

  /**
   * False when the Host header names a host the dashboard is not known by.
   * A page on another site can point its own domain name at 127.0.0.1 (DNS
   * rebinding). Its requests are then same-origin, pass isCrossOrigin(),
   * and can read the responses, but carry that domain in Host. An IP
   * address or localhost cannot be pointed anywhere by another site.
   */
  private isAllowedHost(req: Request): boolean {
    const header = req.headers.get("host");
    if (header === null) {
      return true;
    }
    // Only a host and a port: "evil.example@127.0.0.1" would parse as the
    // address after the "@".
    if (!/^[A-Za-z0-9.:[\]-]+$/.test(header)) {
      return false;
    }
    let hostname: string;
    try {
      hostname = new URL(`http://${header}`).hostname.toLowerCase().replace(/\.$/, "");
    } catch {
      return false;
    }
    if (/^\d+\.\d+\.\d+\.\d+$/.test(hostname) || hostname.startsWith("[")) {
      return true;
    }
    if (hostname === "localhost" || hostname.endsWith(".localhost")) {
      return true;
    }
    return this.allowedHosts.has(hostname);
  }

  /**
   * True for a request that a page from another origin made the browser
   * send. The body is JSON, but nothing here depends on the Content-Type, so
   * any web page the operator has open could post an action as a plain form
   * or a no-cors fetch. Browsers name the sending page in Origin, and in
   * Sec-Fetch-Site whether it is this one. Requests without either header
   * (curl, scripts) are not from a browser and pass.
   */
  private isCrossOrigin(req: Request): boolean {
    // The browser sets Sec-Fetch-Site and a page cannot change it, so when
    // it is there it decides. Comparing Origin with Host as well would
    // refuse the dashboard's own requests behind a reverse proxy that
    // rewrites Host.
    const site = req.headers.get("sec-fetch-site");
    if (site !== null) {
      return site !== "same-origin" && site !== "none";
    }
    // Browsers that do not send Sec-Fetch-Site.
    const origin = req.headers.get("origin");
    if (origin === null) {
      return false;
    }
    try {
      return new URL(origin).host !== (req.headers.get("host") ?? new URL(req.url).host);
    } catch {
      // "null", the origin of sandboxed pages and local files
      return true;
    }
  }

  private async handleAction(req: Request): Promise<Response> {
    let body: AdminActionRequest;
    try {
      body = (await req.json()) as AdminActionRequest;
    } catch {
      return this.jsonResponse({ ok: false, error: "invalid JSON body" }, 400);
    }
    if (typeof body !== "object" || body === null) {
      return this.jsonResponse({ ok: false, error: "invalid JSON body" }, 400);
    }

    try {
      switch (body.action) {
        case "start":
          return this.handleStartAction();
        case "stop": {
          const response = await this.mc.operatorCommand("stop");
          return this.jsonResponse({ ok: true, response });
        }
        case "say": {
          const message = typeof body.message === "string" ? body.message.trim() : "";
          if (!message || message.length > 256 || INVALID_MESSAGE_CHARS.test(message)) {
            return this.jsonResponse({ ok: false, error: "invalid message" }, 400);
          }
          const response = await this.mc.operatorCommand(`say ${message}`);
          return this.jsonResponse({ ok: true, response });
        }
        case "whitelist": {
          const command = this.buildWhitelistCommand(body);
          if (!command) {
            return this.jsonResponse({ ok: false, error: "invalid whitelist action" }, 400);
          }
          const response = await this.mc.operatorCommand(command);
          return this.jsonResponse({ ok: true, response });
        }
        default:
          return this.jsonResponse({ ok: false, error: "unsupported action" }, 400);
      }
    } catch (err) {
      const message = err instanceof Error ? err.message : "command failed";
      return this.jsonResponse({ ok: false, error: message }, 500);
    }
  }

  private handleStartAction(): Response {
    const startCmd = (process.env.MC_ADMIN_START_CMD ?? "").trim();
    if (!startCmd) {
      return this.jsonResponse(
        {
          ok: false,
          error: "start command not configured (set MC_ADMIN_START_CMD)",
        },
        501,
      );
    }

    if (this.serverRunning) {
      return this.jsonResponse({ ok: true, response: "Server already running" });
    }

    const parts = startCmd.split(/\s+/).filter((part) => part.length > 0);
    if (parts.length === 0) {
      return this.jsonResponse({ ok: false, error: "invalid start command" }, 400);
    }
    if (!ALLOWED_START_COMMANDS.has(parts[0])) {
      return this.jsonResponse({ ok: false, error: "start command is not allowed" }, 400);
    }
    if (!parts.slice(1).every((part) => /^[A-Za-z0-9_=-]+$/.test(part))) {
      return this.jsonResponse({ ok: false, error: "start command args contain unsupported characters" }, 400);
    }

    const serverDir = process.env.MC_SERVER_DIR ?? "";
    const resolvedServerDir = resolve(serverDir);
    if (!serverDir || !isAbsolute(serverDir) || resolvedServerDir !== serverDir) {
      return this.jsonResponse({ ok: false, error: "invalid MC_SERVER_DIR" }, 400);
    }

    Bun.spawn(parts, {
      cwd: resolvedServerDir,
      stdout: "ignore",
      stderr: "ignore",
    });
    return this.jsonResponse({ ok: true, response: "Start command launched" });
  }

  private buildWhitelistCommand(body: AdminActionRequest): string {
    const mode = body.mode ?? "list";
    if (!WHITELIST_MODES.has(mode)) {
      return "";
    }
    if (mode === "on" || mode === "off" || mode === "list" || mode === "reload") {
      return `whitelist ${mode}`;
    }

    const player = typeof body.player === "string" ? body.player.trim() : "";
    return whitelistCommand(mode === "remove" ? "remove" : "add", player, this.floodgatePrefix);
  }

  private sseResponse(): Response {
    const encoder = new TextEncoder();
    let client: SseClient | null = null;

    const stream = new ReadableStream<Uint8Array>({
      start: (controller) => {
        const send = (event: string, payload: unknown) => {
          const data = `event: ${event}\ndata: ${JSON.stringify(payload)}\n\n`;
          controller.enqueue(encoder.encode(data));
        };
        const close = () => controller.close();
        client = { send, close };
        this.clients.add(client);

        send("status", this.statusPayload());
        for (const line of this.logBuffer) {
          send("log", { line, timestamp: new Date().toISOString() });
        }
      },
      cancel: () => {
        if (client) {
          this.clients.delete(client);
        }
      },
    });

    return new Response(stream, {
      headers: {
        "Content-Type": "text/event-stream",
        "Cache-Control": "no-cache",
        Connection: "keep-alive",
      },
    });
  }

  private broadcast(event: string, payload: unknown): void {
    for (const client of this.clients) {
      try {
        client.send(event, payload);
      } catch {
        this.clients.delete(client);
      }
    }
  }

  private broadcastStatus(): void {
    this.broadcast("status", this.statusPayload());
  }

  private statusPayload() {
    return {
      serverRunning: this.serverRunning,
      rconConnected: this.mc.rconConnected,
      playerCount: this.mc.players.count,
      players: this.mc.players.online.map((p) => ({
        name: p.name,
        joinedAt: p.joinedAt.toISOString(),
      })),
      stats: this.stats.getSummary(),
    };
  }

  private jsonResponse(body: unknown, status = 200): Response {
    return new Response(JSON.stringify(body), {
      status,
      headers: { "Content-Type": "application/json; charset=utf-8" },
    });
  }

  private dashboardHtml(): string {
    return `<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <title>MC Dad Admin</title>
    <style>
      body { font-family: system-ui, sans-serif; margin: 1rem auto; max-width: 960px; padding: 0 1rem; }
      .card { border: 1px solid #ccc; border-radius: 8px; padding: 0.75rem; margin-bottom: 0.75rem; }
      #logs { background: #111; color: #d8ffd8; height: 260px; overflow-y: auto; font-family: monospace; font-size: 12px; padding: 0.5rem; }
      button { margin-right: 0.5rem; margin-top: 0.25rem; }
      input { margin-right: 0.5rem; }
    </style>
  </head>
  <body>
    <h1>MC Dad Admin</h1>
    <div class="card">
      <div id="status">Loading status…</div>
      <div id="stats"></div>
    </div>
    <div class="card">
      <strong>RCON Actions</strong><br />
      <button onclick="sendAction({ action: 'start' })">Start</button>
      <button onclick="sendAction({ action: 'stop' })">Stop</button>
      <br />
      <input id="sayMessage" placeholder="Message to broadcast" />
      <button onclick="sendSay()">Say</button>
      <br />
      <input id="whitelistPlayer" placeholder="Player (Bedrock: .Gamertag)" />
      <button onclick="sendWhitelist('add')">Whitelist Add</button>
      <button onclick="sendWhitelist('remove')">Whitelist Remove</button>
    </div>
    <div class="card">
      <strong>Live Logs</strong>
      <div id="logs"></div>
    </div>

    <script>
      const statusEl = document.getElementById("status");
      const statsEl = document.getElementById("stats");
      const logsEl = document.getElementById("logs");

      function appendLog(line) {
        const node = document.createElement("div");
        node.textContent = line;
        logsEl.appendChild(node);
        if (logsEl.childElementCount > 400) logsEl.removeChild(logsEl.firstChild);
        logsEl.scrollTop = logsEl.scrollHeight;
      }

      function renderStatus(status) {
        statusEl.textContent = "Running: " + status.serverRunning + " | RCON: " + status.rconConnected + " | Players: " + status.playerCount;
        statsEl.textContent = "Player uptime (s): " + status.stats.totalPlayerSeconds + " | Server uptime (s): " + status.stats.totalServerSeconds +
          " | Player sessions: " + status.stats.playerSessions + " | Server sessions: " + status.stats.serverSessions;
      }

      async function refreshStatus() {
        const res = await fetch("/api/status");
        renderStatus(await res.json());
      }

      async function sendAction(payload) {
        const res = await fetch("/api/rcon", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(payload),
        });
        const data = await res.json();
        if (!data.ok) alert(data.error || "Action failed");
      }

      function sendSay() {
        const message = document.getElementById("sayMessage").value;
        sendAction({ action: "say", message });
      }

      function sendWhitelist(mode) {
        const player = document.getElementById("whitelistPlayer").value;
        sendAction({ action: "whitelist", mode, player });
      }

      const stream = new EventSource("/api/logs/stream");
      stream.addEventListener("status", (event) => renderStatus(JSON.parse(event.data)));
      stream.addEventListener("log", (event) => appendLog(JSON.parse(event.data).line));
      stream.onerror = () => appendLog("[mc-admin] waiting for stream reconnect...");
      refreshStatus();
      setInterval(refreshStatus, 15000);
    </script>
  </body>
</html>`;
  }
}
