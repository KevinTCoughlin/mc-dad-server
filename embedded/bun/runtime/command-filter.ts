// RCON command blocklist — prevents scripts from running dangerous commands.

const DEFAULT_BLOCKED = [
  "op", "deop", "stop", "ban", "ban-ip",
  "pardon", "pardon-ip", "whitelist",
  "save-off", "save-all", "save-on",
];

/** A command name as the blocklist spells it: no leading slash, lower case. */
function commandName(token: string): string {
  return token.replace(/^\//, "").toLowerCase();
}

/**
 * The command names a command line can run. That is its own name, and for
 * `execute` and `return`, the name after each `run`. Paper also accepts every command
 * with its namespace in front (`minecraft:stop`, `bukkit:reload`), so a
 * namespaced name is listed with and without it.
 *
 * Every `run` in an execute line counts, not only the first: which one
 * starts the command depends on how the server parses the arguments before
 * it. A message that contains "run stop" is refused too. For a blocklist
 * that is the safe way to be wrong.
 */
function commandNames(cmd: string): string[] {
  const tokens = cmd.trim().split(/\s+/);
  const names = [commandName(tokens[0] ?? "")];
  const bare = (name: string) => name.slice(name.indexOf(":") + 1);

  if (bare(names[0]) === "execute" || bare(names[0]) === "return") {
    for (let i = 1; i < tokens.length - 1; i++) {
      if (tokens[i].toLowerCase() === "run") {
        names.push(commandName(tokens[i + 1]));
      }
    }
  }
  return names.flatMap((name) => (name.includes(":") ? [name, bare(name)] : [name]));
}

export class CommandFilter {
  private blocked: Set<string>;

  constructor(blocklist?: string[]) {
    const env = process.env.RCON_BLOCKED_COMMANDS;
    if (env !== undefined) {
      // Explicit env var: empty string means allow all, otherwise comma-separated
      this.blocked = new Set(
        env === "" ? [] : env.split(",").map((c) => c.trim().toLowerCase()),
      );
    } else if (blocklist) {
      this.blocked = new Set(blocklist.map((c) => c.toLowerCase()));
    } else {
      this.blocked = new Set(DEFAULT_BLOCKED);
    }
  }

  isAllowed(cmd: string): boolean {
    if (commandNames(cmd).some((name) => this.blocked.has(name))) {
      console.warn(`[mc-scripts] Blocked RCON command: ${cmd}`);
      return false;
    }
    return true;
  }

  block(command: string): void {
    this.blocked.add(command.toLowerCase());
  }

  unblock(command: string): void {
    this.blocked.delete(command.toLowerCase());
  }

  setBlocklist(commands: string[]): void {
    this.blocked = new Set(commands.map((c) => c.toLowerCase()));
  }

  get blockedCommands(): string[] {
    return Array.from(this.blocked);
  }
}
