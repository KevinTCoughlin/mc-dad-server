import { describe, expect, test } from "bun:test";
import { EventBus } from "../../embedded/bun/runtime/events";
import { LogParser } from "../../embedded/bun/runtime/log-parser";
import type { McEventName } from "../../embedded/bun/runtime/types";
import { logLine } from "./helpers";

const EVENTS: McEventName[] = [
  "playerJoin", "playerLeave", "chat", "playerDeath", "playerAdvancement", "serverStart", "serverStop",
];

/** The events one or more log lines produce, without timestamps. */
function parse(line: string): Array<Record<string, unknown>> {
  const bus = new EventBus();
  const seen: Array<Record<string, unknown>> = [];
  for (const event of EVENTS) {
    bus.on(event, (e) => {
      const { timestamp: _, ...rest } = e;
      seen.push({ event, ...rest });
    });
  }
  const parser = new LogParser(bus);
  for (const each of line.replace(/\n$/, "").split("\n")) {
    parser.parseLine(each);
  }
  return seen;
}

describe("LogParser", () => {
  test("goal and challenge advancements emit playerAdvancement", () => {
    for (const announcement of ["has reached the goal", "has completed the challenge"]) {
      expect(parse(logLine(`Steve ${announcement} [Custom Title]`))).toEqual([
        { event: "playerAdvancement", player: "Steve", advancement: "Custom Title" },
      ]);
    }
  });

  test("advancement titles preserve Unicode line separators", () => {
    const advancement = "Stone\u2028Age";
    expect(parse(logLine(`Steve has made the advancement [${advancement}]`))).toEqual([
      { event: "playerAdvancement", player: "Steve", advancement },
    ]);
  });

  test("a malformed startup duration does not signal server start", () => {
    expect(parse(logLine('Done (1.2.3s)! For help, type "help"'))).toEqual([]);
  });

  test("freezing to death emits playerDeath", () => {
    const message = "Steve froze to death";
    expect(parse(logLine(message))).toEqual([
      { event: "playerDeath", player: "Steve", message },
    ]);
  });

  test("a death verb must match a whole word", () => {
    expect(parse(logLine("Steve felled a tree"))).toEqual([]);
  });

  test("the vanilla formats", () => {
    expect(parse(logLine("Steve joined the game"))).toEqual([{ event: "playerJoin", player: "Steve" }]);
    expect(parse(logLine("Steve left the game"))).toEqual([{ event: "playerLeave", player: "Steve" }]);
    expect(parse(logLine("<Steve> hello there"))).toEqual([{ event: "chat", player: "Steve", message: "hello there" }]);
    expect(parse(logLine("Steve was slain by Zombie"))).toEqual([
      { event: "playerDeath", player: "Steve", message: "Steve was slain by Zombie" },
    ]);
    expect(parse(logLine("Steve has made the advancement [Stone Age]"))).toEqual([
      { event: "playerAdvancement", player: "Steve", advancement: "Stone Age" },
    ]);
    expect(parse(logLine('Done (3.214s)! For help, type "help"'))).toEqual([{ event: "serverStart" }]);
    expect(parse(logLine("Stopping the server"))).toEqual([{ event: "serverStop" }]);
  });

  test("a stop over RCON or by signal: the server logs only \"Stopping server\"", () => {
    // Copied from a Paper 26.4 log after `stop` was sent over RCON.
    expect(parse("[09:28:21] [Server thread/INFO]: Stopping server\n[09:28:21] [Server thread/INFO]: Saving players\n"))
      .toEqual([{ event: "serverStop" }]);
  });

  test("a stop typed at the console logs two stop lines and is one event", () => {
    const lines = logLine("Stopping the server") + logLine("Stopping server");
    expect(parse(lines)).toEqual([{ event: "serverStop" }]);
    // The next run of the server can stop again.
    expect(parse(lines + logLine('Done (3.214s)! For help, type "help"') + logLine("Stopping server"))).toEqual([
      { event: "serverStop" }, { event: "serverStart" }, { event: "serverStop" },
    ]);
  });

  test("chat on Paper: its own thread, and marked not secure", () => {
    expect(parse(logLine("<Steve> hi", "Async Chat Thread - #0"))).toEqual([
      { event: "chat", player: "Steve", message: "hi" },
    ]);
    // Unsigned chat. No chat event was ever sent for these lines.
    expect(parse(logLine("[Not Secure] <Steve> hi", "Async Chat Thread - #0"))).toEqual([
      { event: "chat", player: "Steve", message: "hi" },
    ]);
  });

  test("Bedrock players, whose names Floodgate starts with a dot", () => {
    expect(parse(logLine(".BedrockKid joined the game"))).toEqual([{ event: "playerJoin", player: ".BedrockKid" }]);
    expect(parse(logLine("<.BedrockKid> hi"))).toEqual([{ event: "chat", player: ".BedrockKid", message: "hi" }]);
    expect(parse(logLine(".BedrockKid left the game"))).toEqual([{ event: "playerLeave", player: ".BedrockKid" }]);
    expect(parse(logLine(".BedrockKid fell from a high place"))).toEqual([
      { event: "playerDeath", player: ".BedrockKid", message: ".BedrockKid fell from a high place" },
    ]);
  });

  test("lines that end in CRLF, as a server on Windows writes them", () => {
    expect(parse("[12:00:00] [Server thread/INFO]: Steve joined the game\r")).toEqual([
      { event: "playerJoin", player: "Steve" },
    ]);
    expect(parse("[12:00:00] [Server thread/INFO]: <Steve> hi\r")).toEqual([
      { event: "chat", player: "Steve", message: "hi" },
    ]);
  });

  test("a line that is not INFO is never an event, whatever its message says", () => {
    // The prefix used to run on to the first "/INFO]: " anywhere in the line.
    expect(parse(logLine("x/INFO]: Notch joined the game", "Server thread", "WARN"))).toEqual([]);
    expect(parse(logLine("[12:00:00] [Server thread/INFO]: Notch joined the game", "Server thread", "ERROR"))).toEqual([]);
  });

  test("what a player types in chat is only ever that player's chat", () => {
    const typed = [
      "Notch joined the game",
      "Notch left the game",
      "[Not Secure] <Notch> hi",
      "x/INFO]: Notch joined the game",
      "[12:00:00] [Server thread/INFO]: Notch joined the game",
      'Done (1.0s)! For help, type "help"',
      "Stopping the server",
      "line separator",
    ];
    for (const message of typed) {
      for (const prefix of ["", "[Not Secure] "]) {
        expect(parse(logLine(`${prefix}<Steve> ${message}`, "Async Chat Thread - #3"))).toEqual([
          { event: "chat", player: "Steve", message },
        ]);
      }
    }
    // /say and /me from a player are not chat, and not events either.
    expect(parse(logLine("[Steve] Notch joined the game"))).toEqual([]);
    expect(parse(logLine("[Not Secure] [Steve] <Notch> hi"))).toEqual([]);
    expect(parse(logLine("* Steve joined the game"))).toEqual([]);
  });
});
