import { useRef, useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { Ellipsis } from "lucide-react";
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
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Textarea } from "@/components/ui/textarea";
import { Confirm, ErrorAlert, Field } from "@/components/common";
import { itemAction } from "@/features/board/api";
import { primaryAction } from "@/features/board/columns";
import { useAction } from "@/lib/hooks";
import type { Item } from "@/lib/types";

const CANCEL = {
  title: "Cancel this card?",
  description: "The running work is stopped and the card moves to Needs You.",
  action: "Cancel card",
};

/** One primary button and a menu for the rest. `children` sit on the same row. */
export function CardActions(props: {
  item: Item;
  onChange: (i: Item) => void;
  children?: ReactNode;
}) {
  const { item } = props;
  const action = useAction();
  const [dialog, setDialog] = useState<"send-back" | "cancel" | null>(null);
  const menu = useRef<HTMLButtonElement>(null);
  const act = (name: Item["actions"][number], body?: { note: string }) =>
    action.run(async () => props.onChange(await itemAction(item.id, name, body)));
  const primary = primaryAction(item.actions);
  const rest = item.actions.filter((a) => a !== primary);
  // The dialogs have no trigger of their own, so give focus back to the menu.
  const refocus = (e: Event) => {
    e.preventDefault();
    menu.current?.focus();
  };
  const close = (open: boolean) => !open && setDialog(null);

  return (
    <>
      <ErrorAlert error={action.error} />
      <div className="flex flex-wrap items-center gap-1">
        {props.children}
        <div className="ml-auto flex items-center gap-1">
          {primary === "approve" ? (
            <Button asChild size="sm">
              <Link to={`/items/${item.id}`} aria-label="Review and approve">
                Review
              </Link>
            </Button>
          ) : (
            primary && (
              <Button size="sm" disabled={action.busy} onClick={() => void act(primary)}>
                {primary === "retry" ? "Retry" : "Process"}
              </Button>
            )
          )}
          {rest.length > 0 && (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button ref={menu} size="icon" variant="ghost" className="size-8"
                  disabled={action.busy} aria-label={`More actions for #${item.number}`}>
                  <Ellipsis aria-hidden />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                {rest.includes("approve") && (
                  <DropdownMenuItem asChild>
                    <Link to={`/items/${item.id}`}>Review and approve</Link>
                  </DropdownMenuItem>
                )}
                {rest.includes("send-back") && (
                  <DropdownMenuItem onSelect={() => setDialog("send-back")}>
                    Send back
                  </DropdownMenuItem>
                )}
                {rest.includes("cancel") && (
                  <DropdownMenuItem onSelect={() => setDialog("cancel")}>Cancel</DropdownMenuItem>
                )}
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </div>
      </div>
      <SendBack busy={action.busy} onSend={(note) => act("send-back", { note })}
        open={dialog === "send-back"} onOpenChange={close} onCloseAutoFocus={refocus} />
      <Confirm {...CANCEL} open={dialog === "cancel"} onOpenChange={close}
        onCloseAutoFocus={refocus} onConfirm={() => void act("cancel")} />
    </>
  );
}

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
            {...CANCEL}
            onConfirm={() => void act("cancel")}
          />
        )}
      </div>
    </div>
  );
}

function SendBack(props: {
  busy: boolean;
  onSend: (note: string) => Promise<boolean>;
  /** Given: there is no trigger button and the caller drives the dialog. */
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  onCloseAutoFocus?: (e: Event) => void;
}) {
  const [own, setOwn] = useState(false);
  const open = props.open ?? own;
  const setOpen = props.onOpenChange ?? setOwn;
  const [note, setNote] = useState("");
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      {props.open === undefined && (
        <DialogTrigger asChild>
          <Button size="sm" variant="outline" disabled={props.busy}>
            Send back
          </Button>
        </DialogTrigger>
      )}
      <DialogContent
        {...(props.onCloseAutoFocus && { onCloseAutoFocus: props.onCloseAutoFocus })}
      >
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
