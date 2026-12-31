import { useState, type ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { Choice, ErrorAlert, Field, Loading } from "@/components/common";
import { createProject, listAccounts, listRepos } from "@/features/projects/api";
import { useAction, useLoad } from "@/lib/hooks";
import { API } from "@/lib/request";
import type { Account, Project } from "@/lib/types";

/** Two steps: the account the GitHub App is installed on, then a repository. */
export function AddProject(props: {
  projects: Project[];
  onAdded: (p: Project) => void;
  /** Called when the user leaves for GitHub. */
  onLeave?: () => void;
  /** Shown under the error when the accounts cannot be listed. */
  errorAction?: ReactNode;
}) {
  const accounts = useLoad("accounts", listAccounts);
  const [installation, setInstallation] = useState("");

  if (!accounts.data) {
    return (
      <div className="flex flex-col gap-3">
        <Loading error={accounts.error} />
        {accounts.error && props.errorAction}
      </div>
    );
  }
  const selected = accounts.data.find((a) => String(a.installation_id) === installation);

  return (
    <div className="flex flex-col gap-3">
      <Field label="1. Select organization" hint="Your account and organizations with the GitHub App installed.">
        {(id) => (
          <div className="flex flex-wrap items-center gap-2">
            <div className="w-full sm:w-72">
              <Choice
                id={id}
                placeholder="Select an organization"
                value={installation}
                onChange={setInstallation}
                options={accounts.data!.map((a) => ({
                  value: String(a.installation_id),
                  label: accountLabel(a),
                }))}
              />
            </div>
            <Button asChild variant="outline">
              <a href={`${API}/github/install`} onClick={props.onLeave}>Add organization</a>
            </Button>
          </div>
        )}
      </Field>
      {selected?.suspended && (
        <ErrorAlert error={`The GitHub App is suspended on ${selected.login}.`} />
      )}
      {selected && !selected.suspended && (
        <Repositories
          key={selected.installation_id}
          account={selected}
          projects={props.projects}
          onAdded={props.onAdded}
        />
      )}
    </div>
  );
}

function accountLabel(a: Account) {
  const kind = a.organization ? "organization" : "personal";
  return `${a.login} (${kind}${a.suspended ? ", suspended" : ""})`;
}

function Repositories(props: {
  account: Account;
  projects: Project[];
  onAdded: (p: Project) => void;
}) {
  const installation = props.account.installation_id;
  const repos = useLoad(`repos:${installation}`, () => listRepos(installation));
  const [repoId, setRepoId] = useState("");
  const action = useAction();

  if (!repos.data) return <Loading error={repos.error} />;
  const added = new Set(props.projects.map((p) => p.repo_id));
  const available = repos.data.filter((r) => !added.has(r.id));

  return (
    <div className="flex flex-col gap-3">
      <ErrorAlert error={action.error} />
      {available.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          No other repository with write access. Grant the GitHub App access to more repositories
          of {props.account.login} through Add organization.
        </p>
      ) : (
        <Field label="2. Select project">
          {(id) => (
            <div className="flex flex-wrap items-center gap-2">
              <div className="w-full sm:w-72">
                <Choice
                  id={id}
                  placeholder="Select a repository"
                  value={repoId}
                  onChange={setRepoId}
                  options={available.map((r) => ({ value: String(r.id), label: r.full_name }))}
                />
              </div>
              <Button
                disabled={!repoId || action.busy}
                onClick={() =>
                  action.run(async () => {
                    const p = await createProject(installation, Number(repoId));
                    setRepoId("");
                    props.onAdded(p);
                  })
                }
              >
                Add project
              </Button>
            </div>
          )}
        </Field>
      )}
    </div>
  );
}
