import { expect, test } from "bun:test";
import { loginMethods } from "./login";

test("Given opencode, then only import is offered", () => {
  expect(loginMethods("opencode")).toEqual(["import"]);
});

test("Given agy, then only an API key is offered", () => {
  expect(loginMethods("agy")).toEqual(["api_key"]);
});

test("Given a CLI added later, then every method is offered", () => {
  expect(loginMethods("new-cli")).toHaveLength(3);
});
