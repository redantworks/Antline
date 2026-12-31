import { useId, type ReactNode } from "react";
import { useSearchParams } from "react-router-dom";
import { AlertCircle } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import type { Project } from "@/lib/types";

export function ErrorAlert({ error }: { error: string | null }) {
  if (!error) return null;
  return (
    <Alert variant="destructive">
      <AlertCircle className="size-4" aria-hidden />
      <AlertTitle>Error</AlertTitle>
      <AlertDescription>{error}</AlertDescription>
    </Alert>
  );
}

export function Loading({ error }: { error: string | null }) {
  return error ? (
    <ErrorAlert error={error} />
  ) : (
    <div role="status" className="flex flex-col gap-3">
      <span className="sr-only">Loading…</span>
      <Skeleton className="h-8 w-48" />
      <Skeleton className="h-24 w-full" />
    </div>
  );
}

export function PageHeader(props: { title: string; description?: string; children?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-start justify-between gap-4">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-bold tracking-tight">{props.title}</h1>
        {props.description && (
          <p className="text-sm text-muted-foreground">{props.description}</p>
        )}
      </div>
      <div className="flex flex-wrap items-center gap-2">{props.children}</div>
    </div>
  );
}

export function Field(props: {
  label: string;
  hint?: string;
  children: (id: string) => ReactNode;
}) {
  const id = useId();
  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor={id}>{props.label}</Label>
      {props.children(id)}
      {props.hint && <p className="text-xs text-muted-foreground">{props.hint}</p>}
    </div>
  );
}

export function Choice<T extends string>(props: {
  value: T | "";
  onChange: (v: T) => void;
  options: { value: T; label: string }[];
  placeholder?: string;
  id?: string;
  label?: string;
  disabled?: boolean;
}) {
  return (
    <Select
      value={props.value}
      // Radix reports "" while the options are still loading.
      onValueChange={(v) => v && props.onChange(v as T)}
      disabled={props.disabled ?? false}
    >
      <SelectTrigger id={props.id} aria-label={props.label}>
        <SelectValue placeholder={props.placeholder ?? "Select…"} />
      </SelectTrigger>
      <SelectContent>
        {props.options.map((o) => (
          <SelectItem key={o.value} value={o.value}>
            {o.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

export function Confirm(props: {
  /** Without a trigger the caller drives `open`, e.g. from a menu. */
  trigger?: ReactNode;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  onCloseAutoFocus?: (e: Event) => void;
  title: string;
  description: string;
  action: string;
  onConfirm: () => void;
}) {
  return (
    <AlertDialog
      {...(props.open !== undefined && { open: props.open })}
      {...(props.onOpenChange && { onOpenChange: props.onOpenChange })}
    >
      {props.trigger !== undefined && (
        <AlertDialogTrigger asChild>{props.trigger}</AlertDialogTrigger>
      )}
      <AlertDialogContent
        {...(props.onCloseAutoFocus && { onCloseAutoFocus: props.onCloseAutoFocus })}
      >
        <AlertDialogHeader>
          <AlertDialogTitle>{props.title}</AlertDialogTitle>
          <AlertDialogDescription>{props.description}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Back</AlertDialogCancel>
          <AlertDialogAction onClick={props.onConfirm}>{props.action}</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}

/** The selected project lives in ?project= so that links keep it. */
export function useProjectParam() {
  const [params, setParams] = useSearchParams();
  const id = Number(params.get("project"));
  return {
    projectId: Number.isInteger(id) && id > 0 ? id : null,
    setProjectId: (next: number | null) =>
      setParams(
        (current) => {
          const out = new URLSearchParams(current);
          if (next === null) out.delete("project");
          else out.set("project", String(next));
          return out;
        },
        { replace: true },
      ),
  };
}

export function ProjectSelect(props: {
  projects: Project[];
  value: number | null;
  onChange: (id: number | null) => void;
  allowAll?: boolean;
}) {
  const options = props.projects.map((p) => ({ value: String(p.id), label: p.full_name }));
  if (props.allowAll) options.unshift({ value: "all", label: "All projects" });
  return (
    <div className="w-full sm:w-64">
      <Choice
        label="Project"
        placeholder="Select a project"
        value={props.value === null ? (props.allowAll ? "all" : "") : String(props.value)}
        onChange={(v) => props.onChange(v === "all" ? null : Number(v))}
        options={options}
      />
    </div>
  );
}
