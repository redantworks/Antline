import { forwardRef } from "react";
import { Link, useLocation, type LinkProps } from "react-router-dom";
import { openState } from "@/features/board/modal";

/** A link that opens the card as a modal over the current page. */
export const CardLink = forwardRef<HTMLAnchorElement, Omit<LinkProps, "to" | "state"> & { itemId: number }>(
  function CardLink({ itemId, ...props }, ref) {
    const location = useLocation();
    return <Link ref={ref} {...props} to={`/items/${itemId}`} state={openState(location)} />;
  },
);
