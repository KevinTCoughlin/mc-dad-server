# Scripting Sidecar (Experimental)

The `--experimental-bun` flag enables a TypeScript/JavaScript scripting sidecar powered by [Bun](https://bun.sh). It runs alongside the Minecraft server, tails the server log for events, and connects via RCON to send commands.

The sidecar targets Bun 1.5 or later. The installer detects your Bun version and upgrades it when it is older than 1.5.

```bash
mc-dad-server install --experimental-bun
```

## Quick Start

Scripts live in `~/minecraft-server/bun-scripts/scripts/`. Drop a `.ts` or `.js` file there and restart the server.

```typescript
// scripts/welcome.ts
declare const mc: import("../runtime/server").McServer;

mc.on("playerJoin", async (e) => {
  await mc.say(`Welcome, ${e.player}!`);
});
```

An example script is deployed on first install. See `bun-scripts/scripts/example.ts` for a full demo.

## Events

Listen for server events with `mc.on()`:

| Event | Payload | When |
|-------|---------|------|
| `playerJoin` | `{ player, timestamp }` | Player joins |
| `playerLeave` | `{ player, timestamp }` | Player leaves |
| `chat` | `{ player, message, timestamp }` | Chat message sent |
| `playerDeath` | `{ player, message, timestamp }` | Player dies |
| `playerAdvancement` | `{ player, advancement, timestamp }` | Advancement earned |
| `serverStart` | `{ timestamp }` | Server finishes starting |
| `serverStop` | `{ timestamp }` | Server begins stopping |
| `rconReady` | `{ timestamp }` | RCON connection established |

## Commands (RCON)

```typescript
await mc.command("time set day");       // raw RCON command
await mc.say("Hello everyone!");        // broadcast message
await mc.kick("player", "reason");      // kick a player
await mc.tp("player", 0, 64, 0);       // teleport
```

All commands flow through the command filter and rate limiter (see [Security](#security) below).

Commands are sent to the server one at a time, in the order they were issued. The promise rejects when the connection closes, when the server has not answered after 30 seconds, or when the command is longer than 1446 bytes (the most the server reads). `mc.command()` returns an empty string when RCON is not connected or the command was filtered or rate-limited.

## Scheduler

```typescript
// Run every 30 minutes
mc.scheduler.every(30 * 60_000, async () => {
  if (mc.players.count > 0) {
    await mc.say("Remember to save your builds!");
  }
});

// Run once after 10 seconds
const task = mc.scheduler.after(10_000, () => {
  console.log("Delayed task ran");
});

// Cancel
task.cancel();
```

## Players

```typescript
mc.players.online;           // PlayerInfo[] — currently connected
mc.players.count;            // number
mc.players.isOnline("Steve"); // boolean
```

## Webhooks

Expose HTTP endpoints for external integrations (CI, Discord bots, dashboards):

```typescript
mc.webhooks.addRoute({
  path: "/api/say",
  method: "POST",
  handler: async (req) => {
    const { message } = await req.json();
    await mc.say(message);
    return Response.json({ ok: true });
  },
});

mc.webhooks.start(9090);
```

The webhook server binds to `127.0.0.1` by default. See [Configuration](#configuration) for overrides. Request bodies are limited to 1 MiB.

A webhook has no authentication of its own, and anything on the machine can call it, including a web page open in a browser there. Check what a handler passes to `mc.command()` or `mc.say()`: `bun-scripts/scripts/example.ts` shows one way.

## NPM Packages

User scripts can import npm packages. Add dependencies to `bun-scripts/package.json`:

```bash
cd ~/minecraft-server/bun-scripts
bun add zod
```

Then import normally in your scripts:

```typescript
import { z } from "zod";
```

For private registries (Azure Artifacts, GitHub Packages, Artifactory), add a `.npmrc` or `bunfig.toml` in the `bun-scripts/` directory.

## Security

The sidecar includes layered security hardening. All features are on by default and configurable via environment variables.

### Command Blocklist

Dangerous RCON commands are blocked by default:

`op`, `deop`, `stop`, `ban`, `ban-ip`, `pardon`, `pardon-ip`, `whitelist`, `save-off`, `save-all`, `save-on`

Blocked attempts are logged: `[mc-scripts] Blocked RCON command: ...`

A blocked command is also blocked with a namespace in front (`minecraft:stop`) and behind `execute ... run`.

The blocklist applies to scripts. The admin dashboard's own Stop, Say and Whitelist buttons are not subject to it.

Scripts can adjust the filter at runtime:

```typescript
mc.commandFilter.block("give");
mc.commandFilter.unblock("save-all");
mc.commandFilter.setBlocklist(["op", "deop", "stop"]);
```

### Rate Limiting

RCON commands are rate-limited with a token bucket (default: 20/s, burst 40). Excess commands are dropped with a warning.

### Webhook Binding

The webhook server binds to `127.0.0.1` by default (not `0.0.0.0`). Privileged ports (< 1024) are rejected. Non-localhost binding logs a warning.

### Script Path Validation

The script loader rejects filenames containing `..`, `/`, or `\` and verifies resolved paths stay within the `scripts/` directory.

### Script Integrity

On first load, a `.manifest.json` is generated with SHA-256 hashes of all scripts. On subsequent loads, modified scripts trigger a warning:

```
[mc-scripts] WARNING: Script modified since last manifest: my-script.ts
```

Regenerate the manifest after intentional changes:

```bash
cd ~/minecraft-server/bun-scripts
bun run runtime/index.ts --rehash
```

### Resource Limits

The Bun process runs in a subshell with `ulimit` constraints:

- **512 MB** virtual memory
- **256** max open file descriptors

These limits only affect the scripting sidecar, not the Java server.

### RCON Password

The RCON password is never written to disk in the sidecar's `.env` file. It is extracted at runtime from `server.properties` and passed as an inline environment variable to the Bun process.

> **Container mode**: When running in `--mode container`, the Go CLI also reads the RCON password from `server.properties` for its own RCON client. The sidecar's RCON and the CLI's RCON use the same credentials and protocol.

## Configuration

All settings are configurable via environment variables in `bun-scripts/.env`:

| Variable | Default | Description |
|----------|---------|-------------|
| `RCON_PORT` | `25575` | RCON port |
| `RCON_HOST` | `127.0.0.1` | RCON host |
| `MC_SERVER_DIR` | Server install dir | Path to Minecraft server |
| `RCON_BLOCKED_COMMANDS` | See [blocklist](#command-blocklist) | Comma-separated blocked commands (empty = allow all) |
| `RCON_RATE_LIMIT` | `20` | Max RCON commands per second |
| `RCON_RATE_BURST` | `40` | Rate limiter burst capacity |
| `MC_ADMIN_HOST` | `127.0.0.1` | Admin dashboard bind address |
| `MC_ADMIN_PORT` | `8080` | Admin dashboard port |
| `MC_ADMIN_START_CMD` | _(unset)_ | Optional command used by dashboard "Start" action |
| `MC_ADMIN_ALLOWED_HOSTS` | _(unset)_ | Comma-separated host names the dashboard answers to, besides IP addresses, `localhost` and `MC_ADMIN_HOST` (a reverse proxy that passes its own `Host` on, a LAN or tailnet name) |
| `MC_FLOODGATE_PREFIX` | `username-prefix` in `plugins/floodgate/config.yml`, else `.` | Floodgate's prefix for Bedrock names. The dashboard sends a name that starts with it (`.Steve`, `.Cool Kid`) to Floodgate's `fwhitelist`. Set it when the sidecar cannot read the server's Floodgate config, as with a container server whose plugins live in a volume |
| `WEBHOOK_HOST` | `127.0.0.1` | Webhook bind address |
| `WEBHOOK_PORT` | `9090` | Webhook port (overrides script-provided value) |

Environment variables set in the shell take precedence over `.env` file values (Bun built-in behavior).

## Smaller standalone admin executable

For a smaller executable on your server, run `bun run build:admin:trim` from
`bun-scripts/`, then restart the server. On Linux x64 with Bun 1.5.0, this
reduced the executable from 161 MB to 89 MB.

Test your custom scripts with the trimmed executable before relying on it. Bun
can omit APIs that the built-in sidecar does not use. Run `bun run build:admin`
from the same directory and restart to restore the full executable. The
installer builds the full executable by default.

## File Layout

```
~/minecraft-server/bun-scripts/
  .env                   # Configuration (auto-generated)
  admin.sqlite           # Player/session uptime history
  mc-dad-admin           # Optional compiled admin executable
  package.json           # Dependencies
  tsconfig.json          # TypeScript config
  runtime/               # Framework (overwritten on upgrade)
    index.ts             # Sidecar bootstrap
    admin.ts             # Bun.serve dashboard + SSE + RCON actions
    server.ts            # McServer API
    command-filter.ts    # RCON command blocklist
    rate-limiter.ts      # Token bucket rate limiter
    integrity.ts         # Script hash verification
    webhooks.ts          # HTTP webhook server
    events.ts            # Typed event bus
    rcon.ts              # RCON protocol client
    log-parser.ts        # Minecraft log parser
    players.ts           # Online player tracker
    stats.ts             # bun:sqlite stats and session history
    scheduler.ts         # Task scheduling
    types.ts             # Type definitions
  scripts/               # Your scripts (preserved across upgrades)
    example.ts           # Example script
```
