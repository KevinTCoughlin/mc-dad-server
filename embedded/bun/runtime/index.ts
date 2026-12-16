// Sidecar boot: creates the global `mc` object, loads user scripts,
// tails the server log for events, and connects RCON.
// Note: Bun automatically loads .env from cwd (env vars take precedence).

import { McServer } from "./server";
import { IntegrityChecker } from "./integrity";
import { StatsStore } from "./stats";
import { AdminControlPlane } from "./admin";
import { envPort } from "./webhooks";
import { readdir } from "node:fs/promises";
import { dirname, join, resolve, relative } from "node:path";

const RCON_PASSWORD = process.env.RCON_PASSWORD ?? "";
const RCON_PORT = envPort("RCON_PORT") ?? 25575;
const RCON_HOST = process.env.RCON_HOST ?? "127.0.0.1";

// bun-scripts/, the directory that holds runtime/, scripts/ and the stats
// database. A `bun build --compile` binary serves its modules from a virtual
// filesystem (/$bunfs/root, or B:\~BUN\root on Windows), so import.meta.dir
// is not a place on disk there. The binary is built into bun-scripts/ itself.
const COMPILED = /^(\/\$bunfs|[A-Za-z]:[\\/]~BUN)([\\/]|$)/.test(import.meta.dir);
const SIDECAR_DIR = COMPILED ? dirname(process.execPath) : resolve(import.meta.dir, "..");
const MC_SERVER_DIR = process.env.MC_SERVER_DIR ?? resolve(SIDECAR_DIR, "..");

// Create the mc server instance
const mc = new McServer(RCON_HOST, RCON_PORT, RCON_PASSWORD);
const stats = new StatsStore(join(SIDECAR_DIR, "admin.sqlite"));
const admin = new AdminControlPlane(mc, stats, MC_SERVER_DIR);
admin.start();

// Expose as global
(globalThis as any).mc = mc;

// --- Path validation utility ---
function isPathWithin(filePath: string, baseDir: string): boolean {
  const resolved = resolve(baseDir, filePath);
  const rel = relative(baseDir, resolved);
  return !rel.startsWith("..") && !rel.includes("/..");
}

// --- Load user scripts ---
const scriptsDir = join(SIDECAR_DIR, "scripts");
const integrity = new IntegrityChecker();

async function loadScripts() {
  let files: string[];
  try {
    const entries = await readdir(scriptsDir);
    files = entries.filter((f) => f.endsWith(".ts") || f.endsWith(".js")).sort();
  } catch {
    console.log("[mc-scripts] No scripts directory found");
    return;
  }

  // Validate script paths
  const safeFiles: string[] = [];
  for (const file of files) {
    if (file.includes("..") || file.includes("/") || file.includes("\\")) {
      console.warn(`[mc-scripts] Skipping script with suspicious filename: ${file}`);
      continue;
    }
    if (!isPathWithin(file, scriptsDir)) {
      console.warn(`[mc-scripts] Skipping script outside scripts directory: ${file}`);
      continue;
    }
    safeFiles.push(file);
  }

  // Handle --rehash flag
  if (process.argv.includes("--rehash")) {
    await integrity.regenerate(scriptsDir, safeFiles);
    process.exit(0);
  }

  // Integrity check
  const mismatched = await integrity.verify(scriptsDir, safeFiles);
  for (const file of mismatched) {
    console.warn(`[mc-scripts] WARNING: Script modified since last manifest: ${file}`);
  }

  for (const file of safeFiles) {
    const path = join(scriptsDir, file);
    try {
      await import(path);
      console.log(`[mc-scripts] Loaded script: ${file}`);
    } catch (err) {
      console.error(`[mc-scripts] Failed to load script ${file}:`, err);
    }
  }
}

await loadScripts();

// --- Tail server log from EOF ---
const logPath = join(MC_SERVER_DIR, "logs", "latest.log");

async function tailLog() {
  const file = Bun.file(logPath);
  if (!(await file.exists())) {
    console.log("[mc-scripts] Waiting for server log...");
    // Wait for the log file to appear
    await new Promise<void>((resolve) => {
      const logsDir = join(MC_SERVER_DIR, "logs");
      const interval = setInterval(async () => {
        if (await Bun.file(logPath).exists()) {
          clearInterval(interval);
          resolve();
        }
      }, 1000);
    });
  }

  // Read current size to start tailing from EOF
  const stat = await file.stat();
  let offset = stat?.size ?? 0;
  let inode = stat?.ino ?? 0;
  let partial = "";
  // A streaming decoder: a poll can end in the middle of a multi-byte
  // character, and decoding each chunk on its own would turn both halves
  // into U+FFFD.
  let decoder = new TextDecoder("utf-8");

  // Poll for new data
  setInterval(async () => {
    try {
      const currentStat = await Bun.file(logPath).stat();
      const currentSize = currentStat?.size ?? 0;
      const currentInode = currentStat?.ino ?? 0;

      // The log was rotated or truncated: restart from the beginning. The
      // size alone does not show a rotation when the new log has already
      // outgrown the old one, which happens when the old one was short.
      if (currentSize < offset || currentInode !== inode) {
        offset = 0;
        inode = currentInode;
        partial = "";
        decoder = new TextDecoder("utf-8");
      }

      if (currentSize > offset) {
        const f = Bun.file(logPath);
        const bytes = await f.slice(offset, currentSize).bytes();
        offset = currentSize;

        const text = partial + decoder.decode(bytes, { stream: true });
        const lines = text.split("\n");
        // Last element may be a partial line
        partial = lines.pop() ?? "";

        for (const rawLine of lines) {
          // A server on Windows ends its log lines with CRLF.
          const line = rawLine.endsWith("\r") ? rawLine.slice(0, -1) : rawLine;
          if (line.trim()) {
            admin.recordLog(line);
            mc.logParser.parseLine(line);
          }
        }
      }
    } catch {
      // Log file may be temporarily unavailable during rotation
    }
  }, 250);
}

tailLog();

// --- Connect RCON (with retries) ---
// The sidecar starts before Java, so the first attempts are refused. If the
// server takes longer to start than the retries last, or is restarted later,
// connect again when its log says it is up.
mc.on("serverStart", () => {
  mc.connectRcon();
});
mc.connectRcon();

// --- Graceful shutdown ---
process.on("SIGTERM", () => {
  admin.stop();
  mc.shutdown();
  process.exit(0);
});
process.on("SIGINT", () => {
  admin.stop();
  mc.shutdown();
  process.exit(0);
});

console.log("[mc-scripts] Scripting sidecar ready");
