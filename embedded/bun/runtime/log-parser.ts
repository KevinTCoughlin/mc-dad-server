// Parses Minecraft server log lines into typed events.

import type { EventBus } from "./events";

// Minecraft log format: [HH:MM:SS] [Thread/LEVEL]: message
// The thread name cannot hold a "]". Without that limit the prefix could run
// on into the message of a WARN or ERROR line that contains "/INFO]: ", and
// the text after it would be parsed as an event.
const LOG_PREFIX = /^\[\d{2}:\d{2}:\d{2}\] \[[^\]]+\/INFO\]: /;

// A player name. Floodgate puts a "." in front of Bedrock players' names.
const NAME = "[.\\w]+";

// Player join: "PlayerName joined the game"
const PLAYER_JOIN = new RegExp(`^(${NAME}) joined the game$`);

// Player leave: "PlayerName left the game"
const PLAYER_LEAVE = new RegExp(`^(${NAME}) left the game$`);

// Chat: "<PlayerName> message". The server puts "[Not Secure] " in front of
// chat that is not signed, which is all chat once a plugin has touched it.
// dotAll, so that a message holding a Unicode line separator still matches.
const CHAT = new RegExp(`^(?:\\[Not Secure\\] )?<(${NAME})> (.+)$`, "s");

// Death messages — covers most vanilla death messages.
// The player name is at the start, followed by a death message verb.
const DEATH_VERBS = [
  "was shot", "was pummeled", "was pricked", "walked into a cactus",
  "drowned", "experienced kinetic energy", "blew up", "was blown up",
  "was killed by", "hit the ground", "fell", "was squashed", "was squished",
  "was stung", "was obliterated", "suffocated", "starved", "was frozen", "froze to death",
  "was burnt", "was roasted", "went up in flames", "burned",
  "tried to swim in lava", "was struck by lightning", "discovered",
  "was fireballed", "was impaled", "didn't want to live",
  "withered away", "died", "was slain", "was killed",
];
const DEATH_PATTERN = new RegExp(
  `^(${NAME}) (${DEATH_VERBS.join("|")})\\b`,
);

// Advancement announcements vary by frame type (task, goal, challenge).
const ADVANCEMENT = new RegExp(`^(${NAME}) has (?:made the advancement|reached the goal|completed the challenge) \\[(.+)\\]$`, "s");

// Server start: "Done (Xs)! For help, type "help""
const SERVER_START = /^Done \(\d+(?:\.\d+)?s\)! For help, type "help"$/;

// Server stop. "Stopping server" is what the server itself logs on every
// shutdown. "Stopping the server" is the reply to a `stop` typed at the
// console, and is not logged when the stop arrives over RCON or as a signal.
const SERVER_STOP = /^(Stopping server|Stopping the server|Closing Server)$/;

export class LogParser {
  // One shutdown can log more than one of the stop lines (a `stop` typed at
  // the console logs two). Only the first is an event.
  private stopping = false;

  constructor(private events: EventBus) {}

  parseLine(line: string): void {
    // A server on Windows ends its log lines with CRLF.
    if (line.endsWith("\r")) line = line.slice(0, -1);

    // Strip the log prefix
    const match = line.match(LOG_PREFIX);
    if (!match) return;
    const msg = line.slice(match[0].length);

    const now = new Date();

    // Player join
    const joinMatch = msg.match(PLAYER_JOIN);
    if (joinMatch) {
      this.events.emit("playerJoin", { player: joinMatch[1], timestamp: now });
      return;
    }

    // Player leave
    const leaveMatch = msg.match(PLAYER_LEAVE);
    if (leaveMatch) {
      this.events.emit("playerLeave", { player: leaveMatch[1], timestamp: now });
      return;
    }

    // Chat
    const chatMatch = msg.match(CHAT);
    if (chatMatch) {
      this.events.emit("chat", { player: chatMatch[1], message: chatMatch[2], timestamp: now });
      return;
    }

    // Death
    const deathMatch = msg.match(DEATH_PATTERN);
    if (deathMatch) {
      this.events.emit("playerDeath", { player: deathMatch[1], message: msg, timestamp: now });
      return;
    }

    // Advancement
    const advMatch = msg.match(ADVANCEMENT);
    if (advMatch) {
      this.events.emit("playerAdvancement", { player: advMatch[1], advancement: advMatch[2], timestamp: now });
      return;
    }

    // Server start
    if (SERVER_START.test(msg)) {
      this.stopping = false;
      this.events.emit("serverStart", { timestamp: now });
      return;
    }

    // Server stop
    if (SERVER_STOP.test(msg) && !this.stopping) {
      this.stopping = true;
      this.events.emit("serverStop", { timestamp: now });
    }
  }
}
