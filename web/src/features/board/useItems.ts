import { useState } from "react";
import { listItems } from "@/features/board/api";
import { useItemStream } from "@/features/board/live";
import { mergeList, upsertItem } from "@/features/board/stream";
import { useLoad } from "@/lib/hooks";
import type { Item } from "@/lib/types";

/** The cards of one project, or of all (null), kept current by the event stream. */
export function useItems(projectId: number | null) {
  const [items, setItems] = useState<Item[] | null>(null);
  const loader = useLoad(`items:${projectId}`, async () => {
    const fetched = await listItems(projectId);
    setItems((current) => mergeList(current ?? [], fetched));
    return true;
  });
  const apply = (next: Item) => {
    if (projectId === null || next.project_id === projectId) {
      setItems((all) => upsertItem(all ?? [], next));
    }
  };
  const streamError = useItemStream(apply, () => void loader.reload());
  return { items, error: loader.error ?? streamError, apply };
}
