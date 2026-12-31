import { useState } from "react";
import { Link } from "react-router-dom";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Textarea } from "@/components/ui/textarea";
import { Confirm, ErrorAlert, Field } from "@/components/common";
import { itemAction } from "@/features/board/api";
import { useAction } from "@/lib/hooks";
import type { Item } from "@/lib/types";

/** `headSha` is known on the card detail only: approval needs the reviewed commit. */
export function ItemActions(props: {
  item: Item;
  headSha?: string;
  onChange: (i: Item) => void;
}) {
  const { item, headSha } = props;
  const action = useAction();
  const can = (a: Item["actions"][number]) => item.actions.includes(a);
  const act = (name: Item["actions"][number], body?: { head_sha?: string; note?: string }) =>
    action.run(async () => props.onChange(await itemAction(item.id, name, body)));

  if (item.actions.length === 0) return null;
  return (
    <div className="flex flex-col gap-2">
      <ErrorAlert error={action.error} />
      <div className="flex flex-wrap gap-2">
        {can("process") && (
          <Button size="sm" disabled={action.busy} onClick={() => void act("process")}>
            Process
          </Button>
        )}
        {can("retry") && (
          <Button size="sm" disabled={action.busy} onClick={() => void act("retry")}>
            Retry
          </Button>
        )}
        {can("approve") &&
          (headSha === undefined ? (
            <Button asChild size="sm">
              <Link to={`/items/${item.id}`}>Review and approve</Link>
            </Button>
          ) : (
            <Confirm
              trigger={
                <Button size="sm" disabled={action.busy}>
                  Approve and merge
                </Button>
              }
              title="Approve and merge?"
              description={`Pull request #${item.pr_number || item.number} at commit ${headSha.slice(0, 7)}.`}
              action="Approve and merge"
              onConfirm={() => void act("approve", { head_sha: headSha })}
            />
          ))}
        {can("send-back") && (
          <SendBack busy={action.busy} onSend={(note) => act("send-back", { note })} />
        )}
        {can("cancel") && (
          <Confirm
            trigger={
              <Button size="sm" variant="outline" disabled={action.busy}>
                Cancel
              </Button>
            }
            title="Cancel this card?"
            description="The running work is stopped and the card moves to Needs You."
            action="Cancel card"
            onConfirm={() => void act("cancel")}
          />
        )}
      </div>
    </div>
  );
}

function SendBack(props: { busy: boolean; onSend: (note: string) => Promise<boolean> }) {
  const [open, setOpen] = useState(false);
  const [note, setNote] = useState("");
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button size="sm" variant="outline" disabled={props.busy}>
          Send back
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Send back with a note</DialogTitle>
          <DialogDescription>The implementer gets the note as its next task.</DialogDescription>
        </DialogHeader>
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            void props.onSend(note.trim()).then((ok) => {
              setOpen(false);
              if (ok) setNote("");
            });
          }}
        >
          <Field label="Note">
            {(id) => (
              <Textarea id={id} required rows={5} maxLength={4000} value={note}
                onChange={(e) => setNote(e.target.value)} />
            )}
          </Field>
          <DialogFooter>
            <Button type="submit" disabled={props.busy || !note.trim()}>
              Send back
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
