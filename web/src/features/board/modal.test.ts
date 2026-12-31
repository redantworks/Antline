import { describe, expect, test } from "bun:test";
import type { Location } from "react-router-dom";
import { background, openState, splitLocation } from "./modal";

const at = (pathname: string, search = "", state: unknown = null): Location => ({
  pathname,
  search,
  hash: "",
  state,
  key: "k",
});

describe("card modal routing", () => {
  test("Given a normal page, then it renders with no modal", () => {
    const board = at("/board", "?project=1&q=login");
    expect(splitLocation(board)).toEqual({ page: board, card: null });
  });

  test("Given a card opened from a page, then that page with its filters stays behind", () => {
    const board = at("/board", "?project=1&q=login");
    expect(splitLocation(at("/items/7", "", openState(board)))).toEqual({ page: board, card: "7" });
  });

  test("Given a direct load, then the card is over the board and not counted as opened in app", () => {
    const { page, card } = splitLocation(at("/items/7"));
    expect([page.pathname, card]).toEqual(["/board", "7"]);
    expect(background(null)).toBeNull();
  });

  test("Given foreign history state, then it is ignored", () => {
    for (const state of [undefined, "x", {}, { background: null }, { background: {} }]) {
      expect(splitLocation(at("/items/7", "", state)).page.pathname).toBe("/board");
    }
  });

  test("Given a bad or missing id, then the modal reports it or no modal opens", () => {
    expect(splitLocation(at("/items/abc")).card).toBe("abc");
    expect(splitLocation(at("/items")).card).toBeNull();
    expect(splitLocation(at("/items/7/x")).card).toBeNull();
  });

  test("Given a link used inside a card, then the original page is kept", () => {
    const dashboard = at("/");
    const inCard = at("/items/7", "", openState(dashboard));
    expect(openState(inCard).background).toEqual(dashboard);
  });
});
