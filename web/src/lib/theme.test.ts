import { describe, expect, test } from "bun:test";

const source = await Bun.file(new URL("../../public/theme.js", import.meta.url)).text();

// Runs the script against a minimal browser.
function load(opts: { saved?: string; osDark?: boolean; blocked?: boolean }) {
  const store = new Map(opts.saved ? [["antline-theme", opts.saved]] : []);
  const media = { matches: !!opts.osDark, onChange: () => {} };
  const state = { dark: false };
  const fail = () => {
    throw new Error("blocked");
  };
  const window = {
    matchMedia: () => ({
      get matches() {
        return media.matches;
      },
      addEventListener: (_: string, fn: () => void) => (media.onChange = fn),
    }),
    addEventListener: () => {},
    localStorage: {
      getItem: (k: string) => (opts.blocked ? fail() : (store.get(k) ?? null)),
      setItem: (k: string, v: string) => (opts.blocked ? fail() : void store.set(k, v)),
    },
  } as unknown as { antlineTheme: { get: () => string; set: (v: string) => void } };
  const document = {
    documentElement: { classList: { toggle: (_: string, on: boolean) => (state.dark = on) } },
  };
  new Function("window", "document", "console", source)(window, document, { warn: () => {} });
  return { theme: window.antlineTheme, state, media, store };
}

describe("theme.js", () => {
  test("follows the OS when nothing valid is saved", () => {
    expect(load({ osDark: true }).state.dark).toBe(true);
    expect(load({ osDark: false }).state.dark).toBe(false);
    expect(load({ saved: "purple", osDark: true }).theme.get()).toBe("system");
  });

  test("a saved choice wins over the OS", () => {
    expect(load({ saved: "light", osDark: true }).state.dark).toBe(false);
    expect(load({ saved: "dark", osDark: false }).state.dark).toBe(true);
  });

  test("set applies and persists", () => {
    const t = load({});
    t.theme.set("dark");
    expect(t.state.dark).toBe(true);
    expect(t.store.get("antline-theme")).toBe("dark");
  });

  test("an OS change applies only to System", () => {
    const t = load({});
    t.media.matches = true;
    t.media.onChange();
    expect(t.state.dark).toBe(true);
    t.theme.set("light");
    t.media.onChange();
    expect(t.state.dark).toBe(false);
  });

  test("still switches when storage is blocked", () => {
    const t = load({ blocked: true });
    t.theme.set("dark");
    expect(t.state.dark).toBe(true);
    expect(t.theme.get()).toBe("dark");
  });
});
