import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Confirm, ErrorAlert, Field, Loading } from "@/components/common";
import { createManifest, disconnect, getApp, getConnection } from "@/features/settings/api";
import { useAction, useLoad } from "@/lib/hooks";
import { API } from "@/lib/request";

// GitHub's manifest flow needs a real form post that leaves the app.
function postManifest(actionUrl: string, value: string) {
  if (new URL(actionUrl).origin !== "https://github.com") {
    throw new Error("Refusing to send the app manifest outside github.com");
  }
  const form = document.createElement("form");
  form.method = "post";
  form.action = actionUrl;
  const field = document.createElement("input");
  field.type = "hidden";
  field.name = "manifest";
  field.value = value;
  form.append(field);
  document.body.append(form);
  form.submit();
}

export function GitHubPanel({ onChange }: { onChange?: () => void }) {
  const app = useLoad("github-app", getApp);
  const conn = useLoad("github-connection", getConnection);
  const [organization, setOrganization] = useState("");
  const action = useAction();

  if (!app.data || !conn.data) return <Loading error={app.error ?? conn.error} />;
  const connected = conn.data.connected && !conn.data.revoked;

  return (
    <div className="flex flex-col gap-3 text-sm">
      <ErrorAlert error={action.error} />
      {!app.data.configured ? (
        <form
          className="flex flex-col gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            void action.run(async () => {
              const m = await createManifest(organization.trim());
              postManifest(m.action_url, m.manifest);
            });
          }}
        >
          <p>This server has no GitHub App yet. Create one first.</p>
          <Field label="Organization (optional)" hint="Empty creates it on your own account.">
            {(id) => (
              <Input id={id} value={organization}
                onChange={(e) => setOrganization(e.target.value)} />
            )}
          </Field>
          <div>
            <Button type="submit" disabled={action.busy}>
              Create GitHub App
            </Button>
          </div>
        </form>
      ) : (
        <>
          {conn.data.revoked && (
            <ErrorAlert error="Access was revoked on GitHub. Connect again." />
          )}
          <p>
            {connected
              ? `Connected as ${conn.data.login ?? "unknown"}.`
              : "No GitHub account is connected."}
          </p>
          <div className="flex flex-wrap gap-2">
            <Button asChild variant={connected ? "outline" : "default"}>
              <a href={`${API}/github/connect`}>
                {connected ? "Authorize again" : "Connect GitHub"}
              </a>
            </Button>
            {connected && (
              <Button asChild variant="outline">
                <a href={`${API}/github/install`}>Add organization</a>
              </Button>
            )}
            {conn.data.connected && (
              <Confirm
                trigger={
                  <Button variant="destructive" disabled={action.busy}>
                    Disconnect
                  </Button>
                }
                title="Disconnect GitHub?"
                description="Work on your projects stops until you connect again."
                action="Disconnect"
                onConfirm={() =>
                  void action.run(async () => {
                    await disconnect();
                    await conn.reload();
                    onChange?.();
                  })
                }
              />
            )}
          </div>
        </>
      )}
    </div>
  );
}
