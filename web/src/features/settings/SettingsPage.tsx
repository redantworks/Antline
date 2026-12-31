import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { ErrorAlert, Loading, PageHeader } from "@/components/common";
import { LimitsForm } from "@/components/LimitsForm";
import { Toggle } from "@/components/Toggle";
import { GitHubPanel } from "@/features/settings/GitHubPanel";
import { getSettings, saveLimits, setPaused } from "@/features/settings/api";
import { useAction, useLoad } from "@/lib/hooks";

export function SettingsPage() {
  const settings = useLoad("settings", getSettings);
  const action = useAction();

  return (
    <div className="flex max-w-3xl flex-col gap-6">
      <PageHeader title="Settings" description="GitHub connection and limits across projects." />
      <Card>
        <CardHeader>
          <CardTitle>GitHub</CardTitle>
        </CardHeader>
        <CardContent>
          <GitHubPanel />
        </CardContent>
      </Card>
      {!settings.data ? (
        <Loading error={settings.error} />
      ) : (
        <>
          <Card>
            <CardHeader>
              <CardTitle>Pause all</CardTitle>
            </CardHeader>
            <CardContent className="flex flex-col gap-3">
              <ErrorAlert error={action.error} />
              <Toggle
                label="Pause all projects"
                hint="No new work is started and nothing is merged automatically."
                checked={settings.data.paused}
                disabled={action.busy}
                onChange={(v) => void action.run(async () => settings.setData(await setPaused(v)))}
              />
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>Global limits</CardTitle>
            </CardHeader>
            <CardContent>
              <LimitsForm
                value={settings.data}
                onSave={async (v) => settings.setData(await saveLimits(v))}
              />
            </CardContent>
          </Card>
        </>
      )}
    </div>
  );
}
