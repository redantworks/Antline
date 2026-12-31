import { useEffect } from "react";
import { Link } from "react-router-dom";
import { Alert, AlertDescription } from "@/components/ui/alert";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { ScrollArea } from "@/components/ui/scroll-area";
import { AddProject } from "@/features/projects/AddProject";
import { forgetAdd, rememberAdd } from "@/features/projects/addIntent";
import type { Project } from "@/lib/types";

export function AddProjectDialog(props: {
  open: boolean;
  installRequested: boolean;
  projects: Project[];
  onClose: () => void;
  onAdded: (p: Project) => void;
}) {
  // Arriving here ends any round trip to GitHub.
  useEffect(() => forgetAdd(), []);

  return (
    <Dialog open={props.open} onOpenChange={(open) => !open && props.onClose()}>
      <DialogContent className="flex h-dvh max-w-lg flex-col gap-0 overflow-hidden p-0 sm:h-auto sm:max-h-[90dvh] sm:w-[calc(100%-2rem)]">
        <DialogHeader className="shrink-0 border-b p-4 pr-12 text-left sm:px-6 sm:pr-12">
          <DialogTitle>Add project</DialogTitle>
          <DialogDescription>Connect a GitHub repository to Antline.</DialogDescription>
        </DialogHeader>
        <ScrollArea className="min-h-0 flex-1">
          <div className="flex flex-col gap-3 p-4 [overflow-wrap:anywhere] sm:p-6">
            {props.installRequested && (
              <Alert>
                <AlertDescription>
                  Installation requested. The organization appears below once an owner approves it.
                </AlertDescription>
              </Alert>
            )}
            <AddProject
              projects={props.projects}
              onAdded={props.onAdded}
              onLeave={() => rememberAdd()}
              errorAction={
                <Link to="/settings" className="text-sm underline underline-offset-4" onClick={() => rememberAdd()}>
                  Check the GitHub connection in Settings
                </Link>
              }
            />
          </div>
        </ScrollArea>
      </DialogContent>
    </Dialog>
  );
}
