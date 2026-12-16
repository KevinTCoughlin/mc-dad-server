import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { AdminControlPlane, floodgatePrefix, whitelistCommand } from "../../embedded/bun/runtime/admin";
import { McServer } from "../../embedded/bun/runtime/server";
import { StatsStore } from "../../embedded/bun/runtime/stats";
import { fakeRcon, freePort, waitFor, type FakeRcon } from "./helpers";

let rcon: FakeRcon;
let mc: McServer;
let admin: AdminControlPlane;
let base: string;

beforeEach(async () => {
  rcon = fakeRcon();
  const port = freePort();
  process.env.MC_ADMIN_HOST = "127.0.0.1";
  process.env.MC_ADMIN_PORT = String(port);
  delete process.env.MC_ADMIN_START_CMD;
  delete process.env.RCON_BLOCKED_COMMANDS;
  delete process.env.MC_FLOODGATE_PREFIX;
  base = `http://127.0.0.1:${port}`;

  mc = new McServer("127.0.0.1", rcon.port, "test-password");
  admin = new AdminControlPlane(mc, new StatsStore(":memory:"));
  admin.start();
  expect(await mc.connectRcon(1, 10)).toBe(true);
});

afterEach(() => {
  admin.stop();
  mc.shutdown();
  rcon.stop();
});

async function action(body: unknown, headers: Record<string, string> = {}): Promise<{ status: number; json: any }> {
  const res = await fetch(`${base}/api/rcon`, {
    method: "POST",
    headers: { "Content-Type": "application/json", ...headers },
    body: typeof body === "string" ? body : JSON.stringify(body),
  });
  const text = await res.text();
  return { status: res.status, json: text ? JSON.parse(text) : null };
}

describe("dashboard actions", () => {
  test("Stop and Whitelist reach the server", async () => {
    // Both are on the script blocklist, which the dashboard's own buttons
    // went through: they answered ok and sent nothing.
    expect(await action({ action: "stop" })).toEqual({ status: 200, json: { ok: true, response: "echo:stop" } });
    expect(await action({ action: "whitelist", mode: "add", player: "Steve" })).toEqual({
      status: 200,
      json: { ok: true, response: "echo:whitelist add Steve" },
    });
    expect(await action({ action: "say", message: " hello " })).toEqual({
      status: 200,
      json: { ok: true, response: "echo:say hello" },
    });
    expect(rcon.commands).toEqual(["stop", "whitelist add Steve", "say hello"]);
  });

  test("the blocklist still applies to scripts", async () => {
    expect(await mc.command("stop")).toBe("");
    expect(rcon.commands).toEqual([]);
  });

  test("an action fails when RCON is down, and the status says so", async () => {
    const status = async () => (await (await fetch(`${base}/api/status`)).json()).rconConnected;
    expect(await status()).toBe(true);

    for (const socket of rcon.open) socket.end();
    expect(await waitFor(() => !mc.rconConnected)).toBe(true);

    expect(await status()).toBe(false);
    expect(await action({ action: "say", message: "anyone?" })).toEqual({
      status: 500,
      json: { ok: false, error: "RCON not connected" },
    });
  });

  test("input that is not what the dashboard sends is refused, not run", async () => {
    const refused: unknown[] = [
      null,
      [],
      "say",
      42,
      {},
      { action: "op" },
      { action: "say" },
      { action: "say", message: "" },
      { action: "say", message: "two\nlines" },
      { action: "say", message: "nul\u0000" },
      { action: "say", message: "x".repeat(257) },
      { action: "say", message: ["hi"] },
      { action: "say", message: { trim: "x" } },
      { action: "whitelist", mode: "add" },
      { action: "whitelist", mode: "add", player: "a b" },
      { action: "whitelist", mode: "add", player: "Steve\nstop" },
      { action: "whitelist", mode: "add", player: ["Steve"] },
      // An unknown mode used to run "whitelist add".
      { action: "whitelist", mode: "bogus", player: "Steve" },
      { action: "whitelist", mode: ["add"], player: "Steve" },
    ];
    for (const body of refused) {
      const { status, json } = await action(body);
      expect({ body, status, ok: json.ok }).toEqual({ body, status: 400, ok: false });
    }
    expect((await action("{not json")).status).toBe(400);
    expect(rcon.commands).toEqual([]);
  });
});

describe("Bedrock players on the whitelist", () => {
  test("a name with Floodgate's prefix goes to fwhitelist", async () => {
    const cases: Array<[string, string, string]> = [
      ["add", ".Steve", "fwhitelist add .Steve"],
      ["remove", ".Steve", "fwhitelist remove .Steve"],
      // A gamertag with a space, typed as the gamertag or as Floodgate's
      // Java name, where the space is "_".
      ["add", ".Cool Kid 42", 'fwhitelist add ".Cool Kid 42"'],
      ["add", ".Cool_Kid_42", 'fwhitelist add ".Cool Kid 42"'],
      // 15 characters, the longest classic gamertag: 16 with the prefix.
      ["add", ".ABCDEFGHIJKLMNO", "fwhitelist add .ABCDEFGHIJKLMNO"],
      ["add", " .Steve ", "fwhitelist add .Steve"],
      // Java names are unchanged.
      ["add", "Alex_2", "whitelist add Alex_2"],
    ];
    for (const [mode, player, command] of cases) {
      expect({ player, ...(await action({ action: "whitelist", mode, player })) }).toEqual({
        player,
        status: 200,
        json: { ok: true, response: `echo:${command}` },
      });
    }
    expect(rcon.commands).toEqual(cases.map(([, , command]) => command));
  });

  test("anything else after the prefix is refused, not run", async () => {
    const refused = [
      ".", "._", ". Steve", ".Steve_", "._Steve", "..Steve", ".@a", ".@e[type=item]", "@a", ".Steve\nstop",
      ".Steve\rop me", ".Steve\u0000", ".Ste§cve", '.Ste"ve', ".Ste\\ve", ".Stéve", ".Ste\u2028ve",
      ".ABCDEFGHIJKLMNOP", "Ste ve", "St",
    ];
    for (const player of refused) {
      const { status, json } = await action({ action: "whitelist", mode: "add", player });
      expect({ player, status, ok: json.ok }).toEqual({ player, status: 400, ok: false });
    }
    expect(rcon.commands).toEqual([]);
  });

  test("the prefix comes from the server's Floodgate config", async () => {
    const dir = mkdtempSync(join(tmpdir(), "mcd-floodgate-"));
    try {
      mkdirSync(join(dir, "plugins", "floodgate"), { recursive: true });
      writeFileSync(join(dir, "plugins", "floodgate", "config.yml"), 'key-file-name: key.pem\nusername-prefix: "*"\nreplace-spaces: true\n');
      admin.stop();
      const port = freePort();
      process.env.MC_ADMIN_PORT = String(port);
      base = `http://127.0.0.1:${port}`;
      admin = new AdminControlPlane(mc, new StatsStore(":memory:"), dir);
      admin.start();

      expect((await action({ action: "whitelist", mode: "add", player: "*Steve" })).json).toEqual({
        ok: true,
        response: "echo:fwhitelist add *Steve",
      });
      expect((await action({ action: "whitelist", mode: "add", player: ".Steve" })).status).toBe(400);
      expect(rcon.commands).toEqual(["fwhitelist add *Steve"]);
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });
});

describe("floodgatePrefix", () => {
  const dirs: string[] = [];
  afterEach(() => {
    for (const dir of dirs.splice(0)) rmSync(dir, { recursive: true, force: true });
  });
  function serverWith(config: string | null): string {
    const dir = mkdtempSync(join(tmpdir(), "mcd-floodgate-"));
    dirs.push(dir);
    if (config !== null) {
      mkdirSync(join(dir, "plugins", "floodgate"), { recursive: true });
      writeFileSync(join(dir, "plugins", "floodgate", "config.yml"), config);
    }
    return dir;
  }

  test.each([
    ["no Floodgate config", null, "."],
    ["the shipped default", '# Floodgate prepends a prefix\nusername-prefix: "."\n', "."],
    ["double quotes", 'username-prefix: "*"\n', "*"],
    ["single quotes", "username-prefix: 'BE_'\n", "BE_"],
    ["plain, with a comment", "username-prefix: ~ # Bedrock\n", "~"],
    ["CRLF lines", 'debug: false\r\nusername-prefix: "+"\r\n', "+"],
    ["only the top-level key", '  username-prefix: "*"\nusername-prefix: "#"\n', "#"],
    // Floodgate replaces a prefix of 16 or more characters with ".".
    ["16 characters", 'username-prefix: "ABCDEFGHIJKLMNOP"\n', "."],
    // No prefix: a Bedrock name looks like a Java one.
    ["empty", 'username-prefix: ""\n', null],
    // Not safe in a command: a selector, a space, a quote, a backslash,
    // a section sign, a line break.
    ["a selector", 'username-prefix: "@"\n', null],
    ["a space", 'username-prefix: "B "\n', null],
    ["a quote", "username-prefix: '\"'\n", null],
    ["a backslash", "username-prefix: '\\'\n", null],
    ["a section sign", 'username-prefix: "§"\n', null],
  ])("%s", (_name, config, want) => {
    expect(floodgatePrefix(serverWith(config), {})).toBe(want);
  });

  test("MC_FLOODGATE_PREFIX wins over the config; an empty one does not", () => {
    const dir = serverWith('username-prefix: "*"\n');
    expect(floodgatePrefix(dir, { MC_FLOODGATE_PREFIX: "+" })).toBe("+");
    expect(floodgatePrefix(dir, { MC_FLOODGATE_PREFIX: "  " })).toBe("*");
    expect(floodgatePrefix("", { MC_FLOODGATE_PREFIX: "@" })).toBe(null);
    expect(floodgatePrefix("", {})).toBe(".");
  });

  test("with no usable prefix only Java names are whitelisted", () => {
    expect(whitelistCommand("add", ".Steve", null)).toBe("");
    expect(whitelistCommand("add", "Steve", null)).toBe("whitelist add Steve");
  });
});

describe("requests from other origins", () => {
  // What any web page can make a browser send without a preflight.
  const simple = { "Content-Type": "text/plain" };

  test("an action posted by another site is refused", async () => {
    const attempts: Array<Record<string, string>> = [
      { ...simple, Origin: "http://evil.example" },
      { ...simple, Origin: "http://evil.example", "Sec-Fetch-Site": "cross-site" },
      // Another port on this machine is another origin.
      { ...simple, Origin: "http://127.0.0.1:1", "Sec-Fetch-Site": "same-site" },
      { ...simple, Origin: "null" },
      { ...simple, "Sec-Fetch-Site": "cross-site" },
    ];
    for (const headers of attempts) {
      const { status, json } = await action({ action: "stop" }, headers);
      expect({ headers, status, json }).toEqual({
        headers,
        status: 403,
        json: { ok: false, error: "cross-origin request refused" },
      });
    }
    expect(rcon.commands).toEqual([]);
  });

  test("the dashboard's own requests, and ones that are not from a browser, pass", async () => {
    expect((await action({ action: "say", message: "a" }, { Origin: base, "Sec-Fetch-Site": "same-origin" })).status).toBe(200);
    expect((await action({ action: "say", message: "b" })).status).toBe(200);
    // Behind a reverse proxy that rewrites Host, Origin names the public
    // address and Host the local one. The browser's own verdict decides.
    const proxied = { Origin: "https://mc.example.com", "Sec-Fetch-Site": "same-origin" };
    expect((await action({ action: "say", message: "c" }, proxied)).status).toBe(200);
    expect(rcon.commands).toEqual(["say a", "say b", "say c"]);
  });
});

describe("requests for another host name", () => {
  // DNS rebinding: a page on rebind.example points that name at 127.0.0.1.
  // Its requests are same-origin to the browser, and carry its name in Host.
  const rebound = () => {
    const host = `rebind.example:${new URL(base).port}`;
    return { Host: host, Origin: `http://${host}`, "Sec-Fetch-Site": "same-origin" };
  };

  test("are refused on every route", async () => {
    expect((await action({ action: "stop" }, rebound())).status).toBe(403);
    for (const path of ["/", "/dashboard", "/api/status", "/api/logs/stream", "/healthz"]) {
      const res = await fetch(`${base}${path}`, { headers: rebound() });
      expect({ path, status: res.status }).toEqual({ path, status: 403 });
      await res.body?.cancel();
    }
    for (const host of ["evil.example@127.0.0.1", "127.0.0.1.evil.example", "localhost.evil.example"]) {
      expect((await action({ action: "stop" }, { Host: host })).status).toBe(403);
    }
    expect(rcon.commands).toEqual([]);
  });

  test("an IP address, localhost and the names in MC_ADMIN_ALLOWED_HOSTS pass", async () => {
    const port = new URL(base).port;
    for (const host of [`127.0.0.1:${port}`, `localhost:${port}`, `LocalHost.:${port}`, `[::1]:${port}`, `192.168.1.20:${port}`]) {
      expect({ host, status: (await action({ action: "say", message: host }, { Host: host })).status }).toEqual({ host, status: 200 });
    }

    process.env.MC_ADMIN_ALLOWED_HOSTS = " mc.home.example , kecodora ";
    process.env.MC_ADMIN_PORT = String(freePort());
    const other = new AdminControlPlane(mc, new StatsStore(":memory:"));
    other.start();
    try {
      const url = `http://127.0.0.1:${process.env.MC_ADMIN_PORT}/api/status`;
      for (const host of ["mc.home.example", "Kecodora:8080"]) {
        expect({ host, status: (await fetch(url, { headers: { Host: host } })).status }).toEqual({ host, status: 200 });
      }
      expect((await fetch(url, { headers: { Host: "rebind.example" } })).status).toBe(403);
    } finally {
      other.stop();
      delete process.env.MC_ADMIN_ALLOWED_HOSTS;
    }
  });
});

test("the dashboard cannot be shown in another site's frame", async () => {
  // A frame would let a page have the operator click Stop through it.
  const res = await fetch(`${base}/`);
  expect(res.headers.get("content-security-policy")).toBe("frame-ancestors 'none'");
  expect(res.headers.get("x-frame-options")).toBe("DENY");
});

test("a body far larger than any action is refused", async () => {
  const res = await fetch(`${base}/api/rcon`, { method: "POST", body: new Uint8Array(1024 * 1024).fill(0x20) });
  expect(res.status).toBe(413);
  expect(rcon.commands).toEqual([]);
});
