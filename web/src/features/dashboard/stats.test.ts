import { describe, expect, test } from "bun:test";
import { matchesCard } from "@/features/board/columns";
import { cardsPerDay, statusCounts } from "@/features/dashboard/stats";

const now = new Date(2026, 2, 10, 15);
const at = (day: number, hour = 12) => new Date(2026, 2, day, hour).toISOString();

describe("cardsPerDay", () => {
  test("gives every day, empty ones included", () => {
    const days = cardsPerDay([], now, 30);
    expect(days).toHaveLength(30);
    expect(days.every((d) => d.open === 0 && d.done === 0)).toBe(true);
  });

  test("splits by current status and drops what is outside the window", () => {
    const days = cardsPerDay(
      [
        { created_at: at(10, 0), status: "done" },
        { created_at: at(10, 23), status: "todo" },
        { created_at: at(4, 0), status: "review" },
        { created_at: at(3, 23), status: "done" },
      ],
      now,
      7,
    );
    expect(days.at(-1)).toMatchObject({ open: 1, done: 1 });
    expect(days[0]).toMatchObject({ open: 1, done: 0 });
    expect(days.reduce((n, d) => n + d.open + d.done, 0)).toBe(3);
  });
});

describe("statusCounts", () => {
  test("counts every status, zero included", () => {
    const counts = statusCounts([{ status: "done" }, { status: "done" }, { status: "todo" }]);
    expect(counts.map((c) => c.count)).toEqual([1, 0, 0, 0, 2]);
  });
});

describe("matchesCard", () => {
  const card = { title: "Fix login Redirect", number: 12, pr_number: 31 };
  test("matches title words in any case and order", () => {
    expect(matchesCard(card, "redirect LOGIN")).toBe(true);
    expect(matchesCard(card, "logout")).toBe(false);
  });
  test("matches the issue or PR number exactly", () => {
    expect(matchesCard(card, "#12")).toBe(true);
    expect(matchesCard(card, "31")).toBe(true);
    expect(matchesCard(card, "1")).toBe(false);
  });
  test("an empty query matches everything", () => {
    expect(matchesCard(card, "  ")).toBe(true);
  });
});
