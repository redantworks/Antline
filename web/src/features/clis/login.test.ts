import { expect, test } from "bun:test";
import { isActive, loginMethods, oauthLogin, pollLogin, safeLink } from "./login";

test("Given opencode, then only import is offered", () => {
  expect(loginMethods("opencode")).toEqual(["import"]);
});

test("Given agy, then an API key is the only pasted credential", () => {
  expect(loginMethods("agy")).toEqual(["api_key"]);
});

test("Given a CLI added later, then every method is offered", () => {
  expect(loginMethods("new-cli")).toHaveLength(3);
});

test("Given an installed CLI with a headless flow, then OAuth is offered", () => {
  for (const name of ["claude", "codex", "muse", "opencode", "agy"]) {
    expect(oauthLogin(name)).toHaveProperty("providers");
  }
});

test("Given agy, then Google sign-in links are shown", () => {
  expect(oauthLogin("agy")).toHaveProperty("providers.0.host", ["accounts.google.com"]);
});

test("Given a link on the provider's host, then it is shown", () => {
  expect(safeLink("https://claude.ai/oauth/authorize?a=1", ["claude.ai"])).toBe(
    "https://claude.ai/oauth/authorize?a=1",
  );
});

test("Given a hostile link, then nothing is shown", () => {
  for (const url of [
    "",
    "javascript:alert(1)",
    "http://claude.ai/x",
    "https://claude.ai.evil.example/x",
    "https://claude.ai@evil.example/x",
    "https://evil.example/https://claude.ai",
    "https://claude.ai:8443/x",
  ]) {
    expect(safeLink(url, ["claude.ai"])).toBe("");
  }
});

test("Given an ended login, then it is no longer polled", () => {
  expect(["starting", "waiting", "done", "failed", "canceled", "expired"].filter(isActive)).toEqual([
    "starting",
    "waiting",
  ]);
});

test("Given failed polls between good ones, then the sign-in goes on", async () => {
  const answers = ["fail", "waiting", "fail", "fail", "fail", "done"];
  const seen: string[] = [];
  await new Promise<void>((resolve, reject) => {
    pollLogin(
      async () => {
        const state = answers.shift() ?? "done";
        if (state === "fail") throw new Error("offline");
        return { state };
      },
      (s) => {
        seen.push(s.state);
        if (s.state === "done") resolve();
      },
      reject,
      1,
    );
  });
  expect(seen).toEqual(["waiting", "done"]);
});

test("Given polls that keep failing, then the sign-in is given up", async () => {
  let reads = 0;
  await new Promise<unknown>((resolve) => {
    pollLogin(
      async () => {
        reads++;
        throw new Error("offline");
      },
      () => {},
      resolve,
      1,
    );
  });
  expect(reads).toBe(4);
});
