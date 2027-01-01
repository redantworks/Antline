import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { ErrorAlert, Loading, PageHeader } from "@/components/common";
import { LimitsForm } from "@/components/LimitsForm";
import { Toggle } from "@/components/Toggle";
import { GitHubPanel } from "@/features/settings/GitHubPanel";
import { NotificationsPanel } from "@/features/settings/NotificationsPanel";
import { getSettings, saveLimits, setPaused } from "@/features/settings/api";
import { useAction, useLoad } from "@/lib/hooks";

export function SettingsPage() {
  const settings = useLoad("settings", getSettings);
  const action = useAction();

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Settings" description="GitHub connection, limits across projects and notifications." />
      <div className="grid items-start gap-6 xl:grid-cols-2">
        <div className="flex min-w-0 flex-col gap-6">
          <Card>
            <CardHeader>
              <CardTitle>GitHub</CardTitle>
            </CardHeader>
            <CardContent>
              <GitHubPanel />
            </CardContent>
          </Card>
          {settings.data && (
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
          )}
        </div>
        {!settings.data ? (
          <Loading error={settings.error} />
        ) : (
          <Card className="min-w-0">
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
        )}
      </div>
      <NotificationsPanel />
    </div>
  );
}
