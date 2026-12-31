import { expect, test } from "bun:test";
import { arr, nullable, num, obj, oneOf, str } from "./schema";

const s = obj({ id: num, names: arr(str), at: nullable(str), kind: oneOf("a", "b") });

test("Given a valid answer, then only known fields are kept", () => {
  expect(s({ id: 0, names: [], at: null, kind: "a", extra: 1 }, "")).toEqual({
    id: 0,
    names: [],
    at: null,
    kind: "a",
  });
});

test("Given a nil Go slice, then it reads as empty", () => {
  expect(arr(str)(null, "")).toEqual([]);
});

test("Given a wrong shape, then the failing field is named", () => {
  expect(() => s({ id: "1", names: [], kind: "a" }, "")).toThrow("id is not a number");
  expect(() => s({ id: 1, names: [2], kind: "a" }, "")).toThrow("names[0]");
  expect(() => s({ id: 1, names: [], kind: "c" }, "")).toThrow("kind");
  expect(() => s(null, "")).toThrow("object");
});
