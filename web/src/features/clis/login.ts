import type { Credential } from "@/features/clis/api";

const ALL: Credential["method"][] = ["token", "api_key", "import"];

// What each adapter accepts. An unknown CLI is offered everything and the
// server rejects what it cannot use.
const METHODS: Record<string, Credential["method"][]> = {
  claude: ["token", "api_key"],
  codex: ["api_key", "token"],
  muse: ["api_key"],
  opencode: ["import"],
  agy: ["api_key"], // see OAUTH.agy
};

export const loginMethods = (name: string): Credential["method"][] => METHODS[name] ?? ALL;

export interface Provider {
  value: string; // "" = the CLI has only one
  label: string;
  host: string[];
  note: string;
}

export type OAuth = { providers: Provider[] } | { unsupported: string };

const only = (label: string, host: string[], note: string): OAuth => ({
  providers: [{ value: "", label, host, note }],
});

// The server enforces the same list (internal/agentcli/oauth.go).
const OAUTH: Record<string, OAuth> = {
  claude: only(
    "Claude subscription",
    ["claude.ai", "claude.com"],
    "Authorize in your browser, then paste the code it shows here.",
  ),
  codex: only(
    "ChatGPT",
    ["auth.openai.com"],
    "Device code login must first be enabled in ChatGPT security settings (workspace admins: in permissions).",
  ),
  muse: only("Meta account", ["auth.meta.com"], "Approve the code in your browser."),
  opencode: {
    providers: [
      {
        value: "openai",
        label: "ChatGPT Plus/Pro",
        host: ["auth.openai.com"],
        note: "Device code login must be enabled in ChatGPT security settings.",
      },
      { value: "github-copilot", label: "GitHub Copilot", host: ["github.com"], note: "github.com accounts only." },
      { value: "xai", label: "xAI", host: ["accounts.x.ai"], note: "Approve the code in your browser." },
      { value: "opencode", label: "OpenCode Console", host: ["opencode.ai"], note: "Approve the code in your browser." },
    ],
  },
  agy: {
    unsupported:
      "Antigravity keeps a Google sign-in in the desktop keyring, which the server's runner does not have, so it cannot be done from here. Use a Gemini API key.",
  },
};

export const oauthLogin = (name: string): OAuth =>
  OAUTH[name] ?? { unsupported: "This CLI has no browser sign-in that works on a server." };

/** The link to show, or "" unless it is https on one of the provider's hosts. */
export function safeLink(raw: string, hosts: string[]): string {
  try {
    const u = new URL(raw);
    const ok = u.protocol === "https:" && !u.username && !u.password && !u.port && hosts.includes(u.hostname);
    return ok ? u.href : "";
  } catch {
    return "";
  }
}

export const isActive = (state: string) => state === "starting" || state === "waiting";

const POLL_FAILURES = 4; // in a row, before the sign-in is given up

/** Polls until the sign-in ends or keeps failing. Returns a stop function. */
export function pollLogin<T extends { state: string }>(
  read: () => Promise<T>,
  onSession: (session: T) => void,
  onGiveUp: (err: unknown) => void,
  delayMs: number,
): () => void {
  let stopped = false;
  let failures = 0;
  let timer: ReturnType<typeof setTimeout>;
  const poll = async () => {
    let next: T;
    try {
      next = await read();
    } catch (err) {
      if (stopped) return;
      if (++failures >= POLL_FAILURES) onGiveUp(err);
      else timer = setTimeout(poll, delayMs * 2 ** (failures - 1));
      return;
    }
    if (stopped) return;
    failures = 0;
    onSession(next);
    if (isActive(next.state)) timer = setTimeout(poll, delayMs);
  };
  timer = setTimeout(poll, delayMs);
  return () => {
    stopped = true;
    clearTimeout(timer);
  };
}
