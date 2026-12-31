// The card detail is a modal over another page; these pick both from the URL.
import { matchPath, type Location } from "react-router-dom";

/** A direct load has no page behind the card, so the board is shown there. */
const BOARD: Location = { pathname: "/board", search: "", hash: "", state: null, key: "behind-card" };

/** The page the card was opened over, kept in history state so Back and reload work. */
export function background(state: unknown): Location | null {
  const found = (state as { background?: Location } | null)?.background;
  return typeof found?.pathname === "string" ? found : null;
}

/** `page` is what the routes render; `card` is the raw id of the modal, if any. */
export function splitLocation(location: Location): { page: Location; card: string | null } {
  const card = matchPath("/items/:id", location.pathname)?.params.id;
  if (card === undefined) return { page: location, card: null };
  return { page: background(location.state) ?? BOARD, card };
}

/** History state for a link that opens a card over `location`. */
export function openState(location: Location) {
  return { background: background(location.state) ?? location };
}
