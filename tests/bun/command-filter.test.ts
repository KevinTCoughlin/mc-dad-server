import { afterEach, beforeEach, expect, test } from "bun:test";
import { CommandFilter } from "../../embedded/bun/runtime/command-filter";

const warn = console.warn;
beforeEach(() => {
  delete process.env.RCON_BLOCKED_COMMANDS;
  console.warn = () => {};
});
afterEach(() => {
  console.warn = warn;
});

test("blocked commands, however they are spelled", () => {
  const filter = new CommandFilter();
  const blocked = [
    "stop",
    "/stop",
    "  STOP  ",
    "op Steve",
    "whitelist add Steve",
    // Paper accepts every command with its namespace in front.
    "minecraft:stop",
    "minecraft:op Steve",
    "bukkit:op Steve",
    "/minecraft:ban Steve",
    // execute runs any command.
    "execute run stop",
    "execute as @a at @s run op Steve",
    "minecraft:execute run minecraft:op Steve",
    "execute if entity @a run execute as @p run ban Steve",
    "execute as run run stop",
    // So does return.
    "return run stop",
    "minecraft:return run op Steve",
  ];
  for (const cmd of blocked) {
    expect({ cmd, allowed: filter.isAllowed(cmd) }).toEqual({ cmd, allowed: false });
  }
});

test("everything else is allowed", () => {
  const filter = new CommandFilter();
  const allowed = [
    "",
    "say stop",
    "say please run stop",
    "say minecraft:stop",
    "stopsound @a",
    "time set day",
    "minecraft:time set day",
    "tp Steve 0 64 0",
    "execute as @a run say hi",
    "execute as @a run tp @s 0 64 0",
    "tellraw @a {\"text\":\"op: stop\"}",
  ];
  for (const cmd of allowed) {
    expect({ cmd, allowed: filter.isAllowed(cmd) }).toEqual({ cmd, allowed: true });
  }
});

test("a namespaced name can be blocked on its own", () => {
  const filter = new CommandFilter(["minecraft:give"]);
  expect(filter.isAllowed("minecraft:give Steve diamond")).toBe(false);
  expect(filter.isAllowed("give Steve diamond")).toBe(true);
});

test("RCON_BLOCKED_COMMANDS replaces the list, and empty allows everything", () => {
  process.env.RCON_BLOCKED_COMMANDS = "Give, kill";
  let filter = new CommandFilter();
  expect(filter.isAllowed("give Steve diamond")).toBe(false);
  expect(filter.isAllowed("execute run kill @e")).toBe(false);
  expect(filter.isAllowed("stop")).toBe(true);

  process.env.RCON_BLOCKED_COMMANDS = "";
  filter = new CommandFilter();
  expect(filter.isAllowed("stop")).toBe(true);
});
