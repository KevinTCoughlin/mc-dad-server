import { expect, test } from "bun:test";
import { EventBus } from "../../embedded/bun/runtime/events";

test("a handler that removes itself does not make the next one miss the event", async () => {
  const bus = new EventBus();
  const calls: string[] = [];
  const once = () => {
    calls.push("once");
    bus.off("serverStart", once);
  };
  bus.on("serverStart", once);
  bus.on("serverStart", () => void calls.push("second"));
  bus.on("serverStart", () => void calls.push("third"));

  await bus.emit("serverStart", { timestamp: new Date() });
  await bus.emit("serverStart", { timestamp: new Date() });

  expect(calls).toEqual(["once", "second", "third", "second", "third"]);
});

test("a handler that throws or rejects does not stop the others", async () => {
  const bus = new EventBus();
  const calls: string[] = [];
  const error = console.error;
  console.error = () => {};
  try {
    bus.on("serverStop", () => {
      throw new Error("sync");
    });
    bus.on("serverStop", async () => {
      throw new Error("async");
    });
    bus.on("serverStop", () => void calls.push("last"));
    await bus.emit("serverStop", { timestamp: new Date() });
  } finally {
    console.error = error;
  }
  expect(calls).toEqual(["last"]);
});
