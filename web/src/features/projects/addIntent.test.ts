import { describe, expect, test } from "bun:test";
import { addPath, addPending, forgetAdd, rememberAdd } from "./addIntent";

function memory() {
  const values = new Map<string, string>();
  return {
    getItem: (k: string) => values.get(k) ?? null,
    setItem: (k: string, v: string) => void values.set(k, v),
    removeItem: (k: string) => void values.delete(k),
  };
}

describe("add project intent", () => {
  test("is pending only between leaving and coming back", () => {
    const store = memory();
    expect(addPending(store)).toBe(false);
    rememberAdd(store);
    expect(addPending(store)).toBe(true);
    forgetAdd(store);
    expect(addPending(store)).toBe(false);
  });

  test("returns to the open dialog, keeping a pending install request", () => {
    expect(addPath(false)).toBe("/project?add=1");
    expect(addPath(true)).toBe("/project?add=1&install=requested");
  });
});
